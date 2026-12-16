package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
)

// anthropicKeySubject binds the sealed key to its purpose (AES-GCM AAD).
const anthropicKeySubject = "ai:anthropic"

// aiSettingsPoll is how soon every process (API, worker) applies a change
// saved by another one; the process that saves applies it at once.
const aiSettingsPoll = 15 * time.Second

// currentAI returns the configuration in force: the environment, with the
// UI settings on top when saved. version changes whenever it does.
func (s *Server) currentAI(ctx context.Context) (cfg ai.Config, version string, saved *ai.Settings, keyFromUI bool, err error) {
	cfg = s.Cfg.AI
	row, ok, err := s.Store.GetAISettings(ctx)
	if err != nil || !ok {
		return cfg, "env", nil, false, err
	}
	var st ai.Settings
	if err := json.Unmarshal(row.Data, &st); err != nil || st.Validate() != nil {
		slog.Warn("configuración de IA guardada inválida: se usa la del entorno")
		return cfg, "env", nil, false, nil
	}
	key := ""
	if len(row.AnthropicKey) > 0 {
		if k, err := s.Sealer.Open(anthropicKeySubject, row.AnthropicKey); err == nil {
			key = k
		} else {
			slog.Warn("no se pudo descifrar la clave de Anthropic guardada", "err", err)
		}
	}
	return st.Apply(cfg, key), row.UpdatedAt.UTC().Format(time.RFC3339Nano), &st, key != "", nil
}

// aiSource feeds the selector (ai.Selector.SetSource).
func (s *Server) aiSource(ctx context.Context) (ai.Config, string, error) {
	c, v, _, _, err := s.currentAI(ctx)
	return c, v, err
}

func (s *Server) requireAIAdmin(c fiber.Ctx) error {
	if !s.Cfg.IsAdmin(user(c).Login) {
		return fail(fiber.StatusForbidden, "solo un administrador puede cambiar la configuración de IA (ADMIN_LOGINS)")
	}
	return c.Next()
}

type aiKeyInfo struct {
	Set    bool   `json:"set"`
	Source string `json:"source,omitempty"` // ui | env
}

type aiSettingsResponse struct {
	CanEdit   bool        `json:"can_edit"`
	Source    string      `json:"source"` // env | ui
	UpdatedBy string      `json:"updated_by,omitempty"`
	UpdatedAt *time.Time  `json:"updated_at,omitempty"`
	Settings  ai.Settings `json:"settings"`
	// The key itself is never returned.
	AnthropicKey aiKeyInfo `json:"anthropic_key"`
	// What the server can run: agy goes through the host bridge in Docker.
	AgyBridge bool      `json:"agy_bridge"`
	Providers []string  `json:"providers"`
	Efforts   []string  `json:"efforts"`
	Status    ai.Status `json:"status"`
}

func (s *Server) aiSettingsPayload(c fiber.Ctx) (aiSettingsResponse, error) {
	ctx := c.Context()
	cfg, _, saved, keyUI, err := s.currentAI(ctx)
	if err != nil {
		return aiSettingsResponse{}, err
	}
	r := aiSettingsResponse{CanEdit: s.Cfg.IsAdmin(user(c).Login), Source: "env", Settings: ai.SettingsFrom(cfg),
		AgyBridge: cfg.AgyBridgeURL != "", Providers: ai.ProviderNames, Efforts: ai.AgyEfforts, Status: s.AI.Status(ctx)}
	if saved != nil {
		r.Source, r.Settings = "ui", *saved
		if row, ok, _ := s.Store.GetAISettings(ctx); ok {
			t := row.UpdatedAt
			r.UpdatedAt, r.UpdatedBy = &t, row.UpdatedBy
		}
	}
	if r.Settings.Order == nil {
		r.Settings.Order = []string{}
	}
	switch {
	case keyUI:
		r.AnthropicKey = aiKeyInfo{Set: true, Source: "ui"}
	case s.Cfg.AI.AnthropicKey != "":
		r.AnthropicKey = aiKeyInfo{Set: true, Source: "env"}
	}
	return r, nil
}

func (s *Server) getAISettings(c fiber.Ctx) error {
	r, err := s.aiSettingsPayload(c)
	if err != nil {
		return err
	}
	return c.JSON(r)
}

type aiSettingsRequest struct {
	Settings ai.Settings `json:"settings"`
	// AnthropicKey replaces the stored key when not empty.
	AnthropicKey      string `json:"anthropic_key"`
	ClearAnthropicKey bool   `json:"clear_anthropic_key"`
}

// checkKey accepts something shaped like an API key (never echoed back).
func checkKey(k string) error {
	if len(k) < 20 || len(k) > 300 {
		return fail(fiber.StatusBadRequest, "la clave de Anthropic no tiene un largo válido")
	}
	for _, r := range k {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return fail(fiber.StatusBadRequest, "la clave de Anthropic tiene caracteres inválidos")
		}
	}
	return nil
}

func (s *Server) putAISettings(c fiber.Ctx) error {
	var req aiSettingsRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return fail(fiber.StatusBadRequest, "cuerpo inválido")
	}
	req.AnthropicKey = strings.TrimSpace(req.AnthropicKey)
	if err := req.Settings.Validate(); err != nil {
		return fail(fiber.StatusBadRequest, err.Error())
	}
	if req.Settings.Order == nil {
		req.Settings.Order = []string{}
	}
	mode, sealed := "keep", []byte(nil)
	switch {
	case req.AnthropicKey != "":
		if err := checkKey(req.AnthropicKey); err != nil {
			return err
		}
		var err error
		if sealed, err = s.Sealer.Seal(anthropicKeySubject, req.AnthropicKey); err != nil {
			return err
		}
		mode = "set"
	case req.ClearAnthropicKey:
		mode = "clear"
	}
	data, _ := json.Marshal(req.Settings)
	u := user(c)
	if err := s.Store.SaveAISettings(c.Context(), data, mode, sealed, u.ID); err != nil {
		return err
	}
	// Never the key: only what changed and who changed it.
	slog.Info("configuración de IA actualizada", "por", u.Login, "orden", strings.Join(req.Settings.Order, ","), "clave_anthropic", mode)
	if err := s.AI.Reload(c.Context()); err != nil {
		return err
	}
	return s.getAISettings(c)
}

func (s *Server) deleteAISettings(c fiber.Ctx) error {
	if err := s.Store.ResetAISettings(c.Context()); err != nil {
		return err
	}
	slog.Info("configuración de IA restablecida a la del entorno", "por", user(c).Login)
	if err := s.AI.Reload(c.Context()); err != nil {
		return err
	}
	return s.getAISettings(c)
}

type aiProbeRequest struct {
	aiSettingsRequest
	Provider string `json:"provider"`
}

// draftProvider builds a provider from the settings being edited (not saved
// yet): the stored key is used unless the form carries a new one.
func (s *Server) draftProvider(c fiber.Ctx) (ai.Provider, error) {
	var req aiProbeRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return nil, fail(fiber.StatusBadRequest, "cuerpo inválido")
	}
	if err := req.Settings.Validate(); err != nil {
		return nil, fail(fiber.StatusBadRequest, err.Error())
	}
	key := strings.TrimSpace(req.AnthropicKey)
	if key != "" {
		if err := checkKey(key); err != nil {
			return nil, err
		}
	}
	base, _, _, _, err := s.currentAI(c.Context())
	if err != nil {
		return nil, err
	}
	if req.ClearAnthropicKey {
		base.AnthropicKey = ""
	}
	p, err := ai.ProviderFor(req.Provider, req.Settings.Apply(base, key))
	if err != nil {
		return nil, fail(fiber.StatusBadRequest, err.Error())
	}
	return p, nil
}

// aiModels lists the models of one provider with the draft settings.
func (s *Server) aiModels(c fiber.Ctx) error {
	p, err := s.draftProvider(c)
	if err != nil {
		return err
	}
	lister, ok := p.(ai.ModelLister)
	if !ok {
		return c.JSON(fiber.Map{"models": []ai.ModelInfo{}})
	}
	ctx, cancel := context.WithTimeout(c.Context(), 40*time.Second)
	defer cancel()
	ms, err := lister.Models(ctx)
	if err != nil {
		return c.JSON(fiber.Map{"models": []ai.ModelInfo{}, "error": err.Error()})
	}
	if ms == nil {
		ms = []ai.ModelInfo{}
	}
	return c.JSON(fiber.Map{"models": ms})
}

// aiTest proves the draft provider answers: availability check, then one
// tiny real request.
func (s *Server) aiTest(c fiber.Ctx) error {
	p, err := s.draftProvider(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	res := fiber.Map{"provider": p.Name()}
	if err := p.Check(ctx); err != nil {
		res["ok"], res["stage"], res["error"] = false, "check", err.Error()
		return c.JSON(res)
	}
	if err := ai.Ping(ctx, p); err != nil {
		res["ok"], res["stage"], res["error"] = false, "ping", firstLine(err.Error())
		return c.JSON(res)
	}
	res["ok"], res["model"], res["latency_ms"] = true, p.Model(), time.Since(start).Milliseconds()
	return c.JSON(res)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
