package datamodel

import (
	"path"

	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func driverKind(module string) string { return detect.DriverKind(module) }

// kindIndex resolves the engine of a file from the driver imports.
type kindIndex struct {
	file map[string]string // path → kind ("" when the file imports several)
	dir  map[string]string
}

func newKindIndex(imports []model.Import) kindIndex {
	ki := kindIndex{file: map[string]string{}, dir: map[string]string{}}
	fileSeen, dirSeen := map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, im := range imports {
		k := driverKind(im.Module)
		if k == "" {
			continue
		}
		d := path.Dir(im.Path)
		if fileSeen[im.Path] == nil {
			fileSeen[im.Path] = map[string]bool{}
		}
		if dirSeen[d] == nil {
			dirSeen[d] = map[string]bool{}
		}
		fileSeen[im.Path][k] = true
		dirSeen[d][k] = true
	}
	only := func(m map[string]bool) string {
		if len(m) != 1 {
			return ""
		}
		for k := range m {
			return k
		}
		return ""
	}
	for p, m := range fileSeen {
		ki.file[p] = only(m)
	}
	for d, m := range dirSeen {
		ki.dir[d] = only(m)
	}
	return ki
}

// of returns the engine for a file, or def (the repo's) when unknown.
func (ki kindIndex) of(p, def string) string {
	if k := ki.file[p]; k != "" {
		return k
	}
	if k := ki.dir[path.Dir(p)]; k != "" {
		return k
	}
	return def
}
