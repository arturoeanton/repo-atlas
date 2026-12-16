package symbols

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

var (
	protoPkgRe     = regexp.MustCompile(`(?m)^\s*package\s+([\w.]+)\s*;`)
	protoServiceRe = regexp.MustCompile(`(?m)^\s*service\s+(\w+)\s*\{`)
	protoRPCRe     = regexp.MustCompile(`(?m)^\s*rpc\s+(\w+)\s*\(\s*(?:stream\s+)?([\w.]+)\s*\)\s*returns\s*\(\s*(?:stream\s+)?([\w.]+)\s*\)`)
	protoMsgRe     = regexp.MustCompile(`(?m)^\s*message\s+(\w+)\s*\{`)
	protoHTTPRe    = regexp.MustCompile(`\b(get|post|put|patch|delete)\s*:\s*"([^"]+)"`)
)

// ParseProto extracts package, services, RPCs and messages from a .proto file.
// tree-sitter has no official proto grammar binding for Go, so this is a
// small line-oriented parser; it is enough for service/rpc/message names.
func ParseProto(path string, src []byte) model.ProtoFile {
	s := string(src)
	pf := model.ProtoFile{Path: path}
	if m := protoPkgRe.FindStringSubmatch(s); m != nil {
		pf.Package = m[1]
	}
	lineAt := func(off int) int { return strings.Count(s[:off], "\n") + 1 }
	svcIdx := protoServiceRe.FindAllStringSubmatchIndex(s, -1)
	for i, m := range svcIdx {
		end := len(s)
		if i+1 < len(svcIdx) {
			end = svcIdx[i+1][0]
		}
		if j := strings.Index(s[m[1]:], "\n}"); j >= 0 && m[1]+j < end {
			end = m[1] + j
		}
		svc := model.ProtoService{Name: s[m[2]:m[3]], Line: lineAt(m[0])}
		body := s[m[1]:end]
		rpcs := protoRPCRe.FindAllStringSubmatchIndex(body, -1)
		for k, r := range rpcs {
			rpc := model.ProtoRPC{
				Name: body[r[2]:r[3]], Input: body[r[4]:r[5]], Output: body[r[6]:r[7]],
				Line: lineAt(m[1] + r[0]), Path: path, Service: svc.Name, Package: pf.Package,
			}
			// grpc-gateway: option (google.api.http) = { get: "/v1/x/{id}" ... }
			optEnd := len(body)
			if k+1 < len(rpcs) {
				optEnd = rpcs[k+1][0]
			}
			opts := body[r[1]:optEnd]
			if strings.Contains(opts, "google.api.http") {
				for _, h := range protoHTTPRe.FindAllStringSubmatchIndex(opts, -1) {
					rpc.HTTP = append(rpc.HTTP, model.ProtoHTTP{Method: strings.ToUpper(opts[h[2]:h[3]]), Path: opts[h[4]:h[5]], Line: lineAt(m[1] + r[1] + h[0])})
				}
			}
			svc.RPCs = append(svc.RPCs, rpc)
		}
		pf.Services = append(pf.Services, svc)
	}
	for _, m := range protoMsgRe.FindAllStringSubmatch(s, -1) {
		pf.Messages = append(pf.Messages, m[1])
	}
	return pf
}

// FuncBody returns the source lines of a function.
func FuncBody(src []byte, f model.Function) string {
	if src == nil {
		return ""
	}
	lines := strings.Split(string(src), "\n")
	if f.Start < 1 || f.Start > len(lines) {
		return ""
	}
	end := f.End
	if end > len(lines) {
		end = len(lines)
	}
	return strings.Join(lines[f.Start-1:end], "\n")
}
