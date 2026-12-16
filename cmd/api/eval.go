package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/app"
)

// evalCase is a question with a known answer on testdata.
type evalCase struct {
	Q string
	// At least one cited file must contain one of these path fragments.
	Files []string
	// The answer must mention at least one of these (case-insensitive).
	Mentions []string
	// Highlighted nodes must not include these (non-existent links).
	NotHighlighted []string
}

var evalCases = []evalCase{
	{Q: "¿Qué repos consumen el evento factura.emitida?", Files: []string{"InvoiceIssuedConsumer.cs"}, Mentions: []string{"billing-service"}, NotHighlighted: []string{"repo:ml-scoring"}},
	{Q: "¿Quién publica en el tópico factura.emitida?", Files: []string{"InvoiceService.java"}, Mentions: []string{"invoices-core"}},
	{Q: "¿Cómo llama api-gateway a invoices-core?", Files: []string{"invoices.go", "clients.go"}, Mentions: []string{"grpc"}},
	{Q: "¿Dónde se calculan los impuestos?", Files: []string{"TaxCalculator.java"}, Mentions: []string{"TaxCalculator"}},
	{Q: "¿Qué se rompe si renombro el campo 7 de invoice.proto?", Files: []string{"invoice.proto"}, Mentions: []string{"tax_breakdown"}, NotHighlighted: []string{"repo:ml-scoring", "repo:platform-monorepo"}},
	{Q: "¿Cómo se autentica una llamada al gateway?", Files: []string{"auth.go"}, Mentions: []string{"jwt", "token"}},
	{Q: "¿Qué estados tiene una factura?", Files: []string{"InvoiceStatus.java", "InvoiceService.java"}, Mentions: []string{"ISSUED", "DRAFT"}},
	{Q: "¿Hay alguna transición de estado sospechosa en invoices-core?", Files: []string{"InvoiceRepairJob.java"}, Mentions: []string{"DRAFT"}},
	{Q: "¿Qué base de datos usa ml-scoring y desde dónde se conecta?", Files: []string{"db.py"}, Mentions: []string{"postgres"}},
	{Q: "¿De dónde saca api-gateway la URL de ml-scoring?", Files: []string{"invoices.go", "gateway.yaml"}, Mentions: []string{"ML_SCORING_URL"}},
	{Q: "¿Qué llamadas salientes no tienen timeout configurado?", Files: []string{"invoices.go"}, Mentions: []string{"timeout", "deadline"}},
	{Q: "¿Qué pasa si falla la publicación en Kafka después de guardar la factura?", Files: []string{"InvoiceService.java"}, Mentions: []string{"outbox"}},
	{Q: "¿Qué paquete del monorepo viola los límites de otro?", Files: []string{"apps/admin"}, Mentions: []string{"auth"}},
	{Q: "¿Qué endpoint del portal web crea una factura?", Files: []string{"invoices.ts"}, Mentions: []string{"/v1/invoices"}},
	{Q: "¿Qué cron existe en ml-scoring y qué hace?", Files: []string{"main.py"}, Mentions: []string{"nightly", "recalcul"}},
	{Q: "¿Qué tablas guardan datos personales y quién las escribe?", Files: []string{"V1__init.sql", "PaymentState.cs"}, Mentions: []string{"customers", "email"}},
	{Q: "¿Hay consultas SQL vulnerables a inyección?", Files: []string{"db.py"}, Mentions: []string{"ml-scoring", "f-string", "inyección"}},
	{Q: "¿Qué rutas no tienen autenticación?", Files: []string{"admin.go", "main.py", "users.controller.ts"}, Mentions: []string{"/admin/reindex", "/score", "/models/reload"}},
	{Q: "¿Dónde hay riesgo de inyección o TLS sin verificar?", Files: []string{"db.py", "BankSandboxClient.cs"}, Mentions: []string{"ServerCertificateCustomValidationCallback", "TLS", "inyección"}},
}

func evalAI(ctx context.Context, cfg app.Config) error {
	sel := ai.NewSelector(cfg.AI)
	st := sel.Status(ctx)
	if !st.Enabled {
		fmt.Println("eval-ai omitida:", st.Message)
		return nil
	}
	fmt.Println("Evaluando con", st.Provider, st.Model)
	dirs, err := sortedDirs(cfg.DemoReposDir)
	if err != nil {
		return err
	}
	var ins []pipeline.RepoInput
	for i, d := range dirs {
		ins = append(ins, pipeline.RepoInput{Ref: model.RepoRef{ID: int64(i + 1), Name: filepath.Base(d), FullName: "acme/" + filepath.Base(d)}, Dir: d})
	}
	res, err := pipeline.Run(ctx, ins, pipeline.Options{Now: time.Now()}, nil)
	if err != nil {
		return err
	}
	w := &ai.Workspace{Slug: "acme", Result: res}
	agent := &ai.Agent{Sel: sel}
	passed := 0
	for i, c := range evalCases {
		var done ai.Event
		var errMsg string
		start := time.Now()
		agent.Run(ctx, w, ai.AgentRequest{Message: c.Q, Context: ai.ScreenContext{View: "topology"}}, func(e ai.Event) {
			switch e.Type {
			case "done":
				done = e
			case "error":
				errMsg = e.Message
			}
		})
		ok, why := grade(c, done, errMsg)
		if ok {
			passed++
		}
		mark := "✗"
		if ok {
			mark = "✓"
		}
		fmt.Printf("%s %2d. %s (%s, %d pasos) %s\n", mark, i+1, c.Q, time.Since(start).Round(time.Second), len(done.Steps), why)
	}
	fmt.Printf("\n%d/%d preguntas aprobadas\n", passed, len(evalCases))
	if passed < len(evalCases)*2/3 {
		return fmt.Errorf("la evaluación no alcanza el mínimo (%d/%d)", passed, len(evalCases))
	}
	return nil
}

func grade(c evalCase, done ai.Event, errMsg string) (bool, string) {
	if errMsg != "" {
		return false, "error: " + errMsg
	}
	cited := false
	for _, ct := range done.Citations {
		for _, f := range c.Files {
			if strings.Contains(ct.Path, f) || strings.Contains(f, "/") && strings.HasPrefix(ct.Path, f) {
				cited = true
			}
		}
	}
	if !cited {
		return false, "no cita ningún archivo esperado"
	}
	low := strings.ToLower(done.Answer)
	mentioned := false
	for _, m := range c.Mentions {
		if strings.Contains(low, strings.ToLower(m)) {
			mentioned = true
		}
	}
	if !mentioned {
		return false, "no menciona " + strings.Join(c.Mentions, " / ")
	}
	for _, h := range done.Highlights {
		for _, id := range h.IDs {
			for _, bad := range c.NotHighlighted {
				if id == bad {
					return false, "resalta un nodo sin relación: " + bad
				}
			}
		}
	}
	return true, ""
}
