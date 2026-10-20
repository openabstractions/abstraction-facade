package grants

import (
	"bytes"
	"os"
	"strings"
	"testing"

	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func TestKeptApplicationClassSelection(t *testing.T) {
	keep, enrollment := strings.Repeat("a", 48), strings.Repeat("b", 48)
	target := KeptApplicationClassTarget{"comfyui", keep, GraphEditCommand, "edit", enrollment}
	selection, err := KeptApplicationClassSelection(target)
	if err != nil || selection.Permission.Action != "abstraction.facade/command.edit" ||
		selection.Permission.ResourceProfile != "abstraction.facade/kept-application-class@1" {
		t.Fatal(selection, err)
	}
	if got, err := DecodeKeptApplicationClassTarget(selection.Selector.Target); err != nil || got != target {
		t.Fatal(got, err)
	}
	for _, changed := range []KeptApplicationClassTarget{
		{"comfyui", strings.Repeat("c", 48), GraphEditCommand, "edit", enrollment},
		{"comfyui", keep, GraphEditCommand, "edit", strings.Repeat("c", 48)},
		{"sketchpad", keep, "canvas.edit", "edit", enrollment},
	} {
		got, err := KeptApplicationClassSelection(changed)
		if err != nil || bytes.Equal(got.Selector.Target, selection.Selector.Target) {
			t.Fatal(got, err)
		}
	}
	// The longest target any manifest can name still decodes.
	longest := KeptApplicationClassTarget{strings.Repeat("a", 64), keep, "k" + strings.Repeat("a", 62) + "." + "v" + strings.Repeat("b", 63), "edit", enrollment}
	if s, err := KeptApplicationClassSelection(longest); err != nil {
		t.Fatal(err)
	} else if got, err := DecodeKeptApplicationClassTarget(s.Selector.Target); err != nil || got != longest {
		t.Fatal(got, err)
	}
	for _, changed := range []KeptApplicationClassTarget{
		{"comfyui", keep, GraphEditCommand, "destroy", enrollment},
		{"comfyui", keep, GraphEditCommand, "commit", enrollment},
		{"comfyui", keep, "graph", "edit", enrollment},
		{"comfyui", keep, "Graph.edit", "edit", enrollment},
		{"comfyui", keep, "graph.edit.more", "edit", enrollment},
		{"comfyui", keep, "k" + strings.Repeat("a", 63) + "." + "v" + strings.Repeat("b", 63), "edit", enrollment},
	} {
		if _, err := KeptApplicationClassSelection(changed); err == nil {
			t.Fatal("invalid command or class admitted", changed)
		}
	}
	if _, err := DecodeKeptApplicationClassTarget(append([]byte(" "), selection.Selector.Target...)); err == nil {
		t.Fatal("noncanonical target admitted")
	}
}

func TestKeptGraphEditPermissionNamesTheTarget(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	subject := wire.Subject{Account: "test-account", Program: exe}
	keep, enrollment := strings.Repeat("a", 48), strings.Repeat("b", 48)
	p, err := KeptGraphEditPermission(subject, KeptApplicationClassTarget{"sketchpad", keep, "canvas.edit", "edit", enrollment}, "Sketchpad")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Display.Selections[0].Operation; got != "Change what is open in Sketchpad" {
		t.Fatalf("operation %q", got)
	}
	if got := p.Display.Selections[0].Disclosure; !strings.Contains(got, "canvas.edit") {
		t.Fatalf("the disclosure names no command: %q", got)
	}
	if _, err := KeptGraphEditPermission(subject, KeptApplicationClassTarget{"sketchpad", keep, "canvas.edit", "edit", enrollment}, ""); err == nil {
		t.Fatal("empty title admitted")
	}
}
