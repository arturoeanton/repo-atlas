package inventory

import "testing"

func TestThirdParty(t *testing.T) {
	cases := []struct {
		path, src string
		roots     []string
		want      bool
	}{
		{"design/libs/bootstrap/5.0.1/js/bootstrap.js", "(function(){})", nil, true},
		{"design/libs/codemirror-5.61.1/mode/textile/textile.js", "x", nil, true},
		{"site/assets/plugins/highcharts/js/highcharts.js", "/*\n Highcharts JS v8.2.0\n (c) 2009-2018 Torstein Honsi\n License: www.highcharts.com/license\n*/\n(function(){})", nil, true},
		{"site/assets/js/navbar.js", "/******/ (function(modules) { // webpackBootstrap", nil, true},
		{"lightbox/lg-vimeo-thumbnail.umd.js", "x", nil, true},
		{"static/js/purchase_vouchers.js", "// Compras\nfunction load() {}", nil, false},
		// a Node project's own file with a license header is still its code
		{"src/server.js", "// Copyright 2024 Acme. Licensed under the Apache License.\nconst app = 1", []string{""}, false},
		{"internal/main.go", "/*! not js */", nil, false},
	}
	for _, c := range cases {
		if got := ThirdParty(c.path, []byte(c.src), c.roots); got != c.want {
			t.Errorf("%s: got %v want %v", c.path, got, c.want)
		}
	}
}
