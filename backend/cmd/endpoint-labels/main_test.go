package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
)

func TestDesktopCatalogSynced(t *testing.T) {
	if err := syncCatalog(filepath.Join("..", "..", "..", "endpoint"), true); err != nil {
		t.Fatal(err)
	}
}

func TestGeneratedLabels(t *testing.T) {
	labels := aiendpointdiscovery.DesktopLabels{
		Tools:        map[string]string{"a": "示例 'Name'", "b": "Example"},
		WindowsTools: []string{"b"}, DarwinTools: []string{"a"},
	}
	for _, win := range []bool{false, true} {
		comment, newline, expected := "//", "\n", "    \"a\","
		if win {
			comment, newline, expected = "#", "\r\n", "  'b'"
		}
		input := "header" + newline + comment + begin + newline + "obsolete" + newline + comment + end + newline + "footer"
		out, err := update(input, labels, win)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "obsolete") || !strings.HasSuffix(out, newline+"footer") || !strings.Contains(out, newline+expected+newline) {
			t.Fatalf("incorrect output: %q", out)
		}
		if win && (!strings.HasPrefix(out, bom+"header") || !strings.Contains(out, "示例 ''Name''")) {
			t.Fatal("PowerShell UTF-8 signature or literal escaping missing")
		}
		again, err := update(out, labels, win)
		if err != nil || out != again {
			t.Fatal("generation is not deterministic")
		}
		if _, err := update(input+input, labels, win); err == nil {
			t.Fatal("accepted duplicated markers")
		}
	}
}
