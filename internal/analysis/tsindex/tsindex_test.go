package tsindex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParse(t *testing.T) {
	ix, err := Parse([]byte(`{"version":1,"files":2,"calls":[
		{"path":"a.ts","line":3,"name":"save","to":{"path":"b.ts","line":1,"name":"save","body":true}},
		{"path":"a.ts","line":4,"name":"map","ext":true},
		{"path":"a.ts","line":5,"name":"run","to":{"path":"b.ts","line":9,"name":"run","body":true}},
		{"path":"a.ts","line":5,"name":"run","to":{"path":"c.ts","line":2,"name":"run","body":true}},
		{"path":"a.ts","line":6,"name":"nothing"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := ix.Lookup("a.ts", 3, "save"); !ok || c.To == nil || c.To.Path != "b.ts" {
		t.Errorf("save: %+v %v", c, ok)
	}
	if c, ok := ix.Lookup("a.ts", 4, "map"); !ok || !c.Ext {
		t.Errorf("map: %+v %v", c, ok)
	}
	// Two calls of one name on a line that bind differently: no answer.
	if _, ok := ix.Lookup("a.ts", 5, "run"); ok {
		t.Error("run: an ambiguous line was answered")
	}
	if _, ok := ix.Lookup("a.ts", 6, "nothing"); ok {
		t.Error("a call without binding was kept")
	}
	if _, err := Parse([]byte(`{"version":7}`)); err == nil {
		t.Error("an unknown version was accepted")
	}
}

// The compiler follows imports, aliases and types where names cannot: two
// functions called «save», a callback parameter named like a function of
// the repo, an interface, the language's library and a package.
func TestRunBindsWhatNamesCannot(t *testing.T) {
	tool, ok := Find()
	if !ok {
		t.Skip("sin Node o sin tools/tsindex/node_modules (make tsindex)")
	}
	dir := t.TempDir()
	files := map[string]string{
		"tsconfig.json":      `{"compilerOptions":{"baseUrl":".","paths":{"@/*":["src/*"]}}}`,
		"src/users/store.ts": "export function save(u: string) { return u }\n",
		"src/orders/store.ts": "export function save(o: number) { return o }\n" +
			"export function next() { return 1 }\n" +
			"export function map(x: number) { return x }\n",
		"src/ports.ts": "export interface Mailer { send(to: string): void }\n" +
			"export class Smtp implements Mailer {\n  send(to: string) { void to }\n}\n",
		"src/handler.ts": "import axios from 'axios'\n" + // 1
			"import { save as keep } from '@/orders/store'\n" + // 2
			"import type { Mailer } from './ports'\n" + // 3
			"export async function handle(mailer: Mailer, next: () => void, ids: number[]) {\n" + // 4
			"  keep(1)\n" + // 5
			"  mailer.send('a')\n" + // 6
			"  next()\n" + // 7
			"  ids.map((i) => i)\n" + // 8
			"  await axios.get('/x')\n" + // 9
			"}\n",
		// A package of the repo's own workspace: not installed, yet its code.
		"packages/auth/package.json": `{"name":"@acme/auth","main":"dist/index.js"}`,
		"packages/auth/src/index.ts": "export function verifyToken(t: string) { return t.length > 0 }\n",
		"src/guard.ts":               "import { verifyToken } from '@acme/auth'\nexport const ok = (t: string) => verifyToken(t)\n",
		// Never opened: a link out of the repo and the packages.
		"node_modules/axios/index.js": "module.exports = { get() {} }\n",
	}
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "secret.ts")
	if err := os.WriteFile(outside, []byte("export function leaked() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "src", "link.ts")); err != nil {
		t.Fatal(err)
	}
	ix, err := Run(context.Background(), tool, dir)
	if err != nil {
		t.Fatal(err)
	}
	if ix.Files != 6 {
		t.Errorf("files: %d, want 6 (no node_modules, no link)", ix.Files)
	}
	if c, _ := ix.Lookup("src/guard.ts", 2, "verifyToken"); c.To == nil || c.To.Path != "packages/auth/src/index.ts" || !c.To.Body {
		t.Errorf("verifyToken (a package of the workspace): ext=%v to=%+v", c.Ext, c.To)
	}
	if c, _ := ix.Lookup("src/handler.ts", 5, "keep"); c.To == nil || c.To.Path != "src/orders/store.ts" || c.To.Line != 1 || c.To.Name != "save" || !c.To.Body {
		t.Errorf("keep (an alias of the save of orders): %+v", c.To)
	}
	if c, _ := ix.Lookup("src/handler.ts", 6, "send"); c.To == nil || c.To.Owner != "Mailer" || c.To.OwnerKind != "interface" || c.To.Body {
		t.Errorf("send (a method of an interface): %+v", c.To)
	}
	if c, _ := ix.Lookup("src/handler.ts", 7, "next"); c.To == nil || c.To.Body || c.To.Path != "src/handler.ts" {
		t.Errorf("next (a parameter, not the next of the repo): %+v", c.To)
	}
	if c, _ := ix.Lookup("src/handler.ts", 8, "map"); !c.Ext {
		t.Errorf("map (the language's library): %+v", c)
	}
	if c, _ := ix.Lookup("src/handler.ts", 9, "get"); !c.Ext {
		t.Errorf("get (a package): %+v", c)
	}
}
