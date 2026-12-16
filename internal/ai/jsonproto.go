package ai

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// The JSON tool protocol is used with providers that have no native tool
// calling (agy in print mode, or LM Studio models without tool support).
// Each turn the model answers with exactly one JSON object:
//   {"action":"tool","tool":"<name>","args":{...}}  or
//   {"action":"answer","answer":"<markdown>"}

var protoSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"action": map[string]any{"type": "string", "enum": []string{"tool", "answer"}},
		"tool":   map[string]any{"type": "string"},
		"args":   map[string]any{"type": "object"},
		"answer": map[string]any{"type": "string"},
	},
	"required": []string{"action"},
}

// protoPrompt renders system, tools and transcript as one prompt.
func protoPrompt(system string, msgs []Message, tools []ToolDef) string {
	var b strings.Builder
	b.WriteString(system)
	if len(tools) > 0 {
		b.WriteString("\n\n## Herramientas disponibles (solo lectura)\n")
		for _, t := range tools {
			params, _ := json.Marshal(t.Parameters)
			fmt.Fprintf(&b, "- %s: %s. Parámetros (JSON schema): %s\n", t.Name, t.Description, params)
		}
		b.WriteString("\n## Protocolo\nResponde SIEMPRE con un único objeto JSON y nada más:\n" +
			`- para usar una herramienta: {"action":"tool","tool":"<nombre>","args":{...}}` + "\n" +
			`- para responder al usuario: {"action":"answer","answer":"<respuesta en markdown con citas>"}` + "\n" +
			"Usa una herramienta por turno. No uses ninguna otra herramienta, archivo ni terminal propios: solo las de esta lista.\n")
	}
	b.WriteString("\n## Conversación\n")
	for _, m := range msgs {
		switch m.Role {
		case "user":
			b.WriteString("\n[usuario]\n" + m.Content + "\n")
		case "assistant":
			if len(m.ToolCalls) > 0 {
				for _, tc := range m.ToolCalls {
					fmt.Fprintf(&b, "\n[asistente] {\"action\":\"tool\",\"tool\":%q,\"args\":%s}\n", tc.Name, string(orEmptyObj(tc.Args)))
				}
			} else {
				b.WriteString("\n[asistente]\n" + m.Content + "\n")
			}
		case "tool":
			fmt.Fprintf(&b, "\n[resultado de %s]\n%s\n", m.Name, m.Content)
		}
	}
	if len(tools) > 0 {
		b.WriteString("\nTu siguiente respuesta (solo el objeto JSON):")
	}
	return b.String()
}

func orEmptyObj(r json.RawMessage) json.RawMessage {
	if len(r) == 0 {
		return json.RawMessage("{}")
	}
	return r
}

var fenceRe = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)```")

// ExtractJSON finds the first JSON object in a model answer. A ```json
// fence is tried first, but the whole answer is the fallback: a string
// inside the JSON may itself contain ``` and cut the fence short.
func ExtractJSON(s string) (json.RawMessage, error) {
	s = strings.TrimSpace(s)
	var candidates []string
	if m := fenceRe.FindStringSubmatch(s); m != nil {
		candidates = append(candidates, strings.TrimSpace(m[1]))
	}
	if m := greedyFenceRe.FindStringSubmatch(s); m != nil {
		candidates = append(candidates, strings.TrimSpace(m[1]))
	}
	candidates = append(candidates, s)
	for _, c := range candidates {
		if v, ok := firstJSON(c); ok {
			return v, nil
		}
	}
	return nil, fmt.Errorf("la respuesta del modelo no contiene JSON válido")
}

var greedyFenceRe = regexp.MustCompile("(?s)```(?:json)?\\s*(.*)```")

func firstJSON(s string) (json.RawMessage, bool) {
	if json.Valid([]byte(s)) {
		return json.RawMessage(s), true
	}
	start := strings.IndexAny(s, "{[")
	for start >= 0 {
		dec := json.NewDecoder(strings.NewReader(s[start:]))
		var v json.RawMessage
		if err := dec.Decode(&v); err == nil {
			return v, true
		}
		next := strings.IndexAny(s[start+1:], "{[")
		if next < 0 {
			break
		}
		start += next + 1
	}
	return nil, false
}

// parseProtoReply turns a JSON-protocol answer into a Reply.
func parseProtoReply(text string, step int) Reply {
	raw, err := ExtractJSON(text)
	if err != nil {
		return Reply{Text: strings.TrimSpace(text)}
	}
	var p struct {
		Action string          `json:"action"`
		Tool   string          `json:"tool"`
		Args   json.RawMessage `json:"args"`
		Answer string          `json:"answer"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return Reply{Text: strings.TrimSpace(text)}
	}
	if p.Action == "tool" && p.Tool != "" {
		return Reply{ToolCalls: []ToolCall{{ID: fmt.Sprintf("call_%d", step), Name: p.Tool, Args: orEmptyObj(p.Args)}}}
	}
	if p.Answer != "" {
		return Reply{Text: p.Answer}
	}
	return Reply{Text: strings.TrimSpace(text)}
}
