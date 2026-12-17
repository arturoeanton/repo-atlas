// Package dartgrammar is the tree-sitter grammar of Dart, copied into the
// repo: parser.c and scanner.c are the generated sources of
// github.com/UserNobody14/tree-sitter-dart (MIT, see LICENSE) at commit
// 0038280b774b65c1b89ba7fec50624d8baed9fe1, unmodified. To update it, copy
// src/parser.c, src/scanner.c and src/tree_sitter/ of a newer commit and
// change the commit named here.
package dartgrammar

// #cgo CFLAGS: -std=c11 -fPIC -w
// #include "tree_sitter/parser.h"
// const TSLanguage *tree_sitter_dart(void);
import "C"

import "unsafe"

// Language returns the tree-sitter language of Dart.
func Language() unsafe.Pointer { return unsafe.Pointer(C.tree_sitter_dart()) }
