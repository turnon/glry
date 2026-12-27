package main

import (
	"errors"
	"testing"

	"github.com/turnon/glry/embedding"
)

func TestEmbedConfigBlank(t *testing.T) {
	defaults := embedding.DefaultEmbedConfig()
	for _, tc := range []struct {
		name string
		cfg  embedding.EmbedConfig
		want bool
	}{
		{"zero", embedding.EmbedConfig{}, true},
		{"defaults", defaults, true},
		{"custom url", embedding.EmbedConfig{URL: "http://example.test/embed"}, false},
		{"custom model", embedding.EmbedConfig{Model: "other"}, false},
		{"custom dimensions", embedding.EmbedConfig{Dimensions: 512}, false},
	} {
		if got := embedConfigBlank(tc.cfg); got != tc.want {
			t.Errorf("%s: embedConfigBlank(%+v) = %v, want %v", tc.name, tc.cfg, got, tc.want)
		}
	}
}

func TestMBDXCommand(t *testing.T) {
	blank := embedding.EmbedConfig{}
	custom := embedding.EmbedConfig{URL: "http://example.test/embed"}
	found := func(name string) (string, error) {
		if name != "uvx" {
			t.Errorf("looked up %q, want uvx", name)
		}
		return "/opt/bin/uvx", nil
	}
	missing := func(string) (string, error) { return "", errors.New("not found") }

	for _, tc := range []struct {
		name     string
		goos     string
		goarch   string
		cfg      embedding.EmbedConfig
		lookPath func(string) (string, error)
		want     string
		ok       bool
	}{
		{"apple silicon blank", "darwin", "arm64", blank, found, "/opt/bin/uvx", true},
		{"apple silicon custom", "darwin", "arm64", custom, found, "", false},
		{"apple silicon without uvx", "darwin", "arm64", blank, missing, "", false},
		{"intel mac", "darwin", "amd64", blank, found, "", false},
		{"linux", "linux", "arm64", blank, found, "", false},
	} {
		got, ok := mbdxCommand(tc.goos, tc.goarch, tc.cfg, tc.lookPath)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: mbdxCommand = %q, %v, want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}
