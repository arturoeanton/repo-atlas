package detect

import (
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

var (
	// «private final ProductCatalogServiceBlockingStub productCatalog;»
	javaStubFieldRe = regexp.MustCompile(`(?m)^[ \t]*(?:@\w+(?:\([^)\n]*\))?[ \t]*)*(?:(?:private|protected|public|final|static)[ \t]+)*(?:\w+\.)*(\w+?)(?:Blocking|BlockingV2|Future)?Stub[ \t]+\w+[ \t]*[;=]`)
	// «@GrpcClient("catalog")» on the field, or Spring gRPC's
	// «@ImportGrpcClients(target = "catalog", types = XBlockingStub.class)».
	javaGrpcClientRe = regexp.MustCompile(`@GrpcClient\(\s*(?:value\s*=\s*)?"([^"]+)"\s*\)\s*(?:(?:private|protected|public|final|static)\s+)*(?:\w+\.)*(\w+?)(?:Blocking|BlockingV2|Future)?Stub\b`)
	javaImportGrpcRe = regexp.MustCompile(`@ImportGrpcClients\(([^)]*)\)`)
	javaTargetRe     = regexp.MustCompile(`target\s*=\s*"([^"]+)"`)
	javaStubClassRe  = regexp.MustCompile(`(\w+?)(?:Blocking|BlockingV2|Future)?Stub\.class`)
)

// javaInjectedStubs finds the gRPC clients a Java or Kotlin program gets
// injected instead of building them: a field typed with the stub the proto
// compiler generates for a service the workspace's .proto files declare.
// The name the container gives the channel is the client's target.
func (d *detector) javaInjectedStubs() {
	if len(d.in.Protos) == 0 {
		return
	}
	paths := make([]string, 0, len(d.in.Sources))
	for p := range d.in.Sources {
		if strings.HasSuffix(p, ".java") || strings.HasSuffix(p, ".kt") {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		if d.generated(p) {
			continue
		}
		src := string(d.in.Sources[p])
		if !strings.Contains(src, "Stub") {
			continue
		}
		known := func(svc string) bool { return len(d.in.Protos[svc]) > 0 && !isGRPCInfra(svc) }
		for _, m := range javaGrpcClientRe.FindAllStringSubmatch(src, -1) {
			if known(m[2]) && d.grpcHost[m[2]] == "" {
				d.grpcHost[m[2]] = m[1]
			}
		}
		for _, m := range javaImportGrpcRe.FindAllStringSubmatch(src, -1) {
			t := javaTargetRe.FindStringSubmatch(m[1])
			if t == nil {
				continue
			}
			for _, c := range javaStubClassRe.FindAllStringSubmatch(m[1], -1) {
				if known(c[1]) && d.grpcHost[c[1]] == "" {
					d.grpcHost[c[1]] = t[1]
				}
			}
		}
		for _, m := range javaStubFieldRe.FindAllStringSubmatchIndex(src, -1) {
			svc := src[m[2]:m[3]]
			if !known(svc) {
				continue
			}
			if _, ok := d.clients[svc]; ok && d.clientRoots[svc][d.moduleRoot(p)] {
				continue
			}
			ev := d.ev(p, strings.Count(src[:m[3]], "\n")+1)
			d.addClient(svc, ev)
			d.addOut(model.Outbound{Kind: model.OutGRPC, Service: svc, Host: d.grpcHost[svc], Resolved: true, Evidence: ev})
		}
	}
}
