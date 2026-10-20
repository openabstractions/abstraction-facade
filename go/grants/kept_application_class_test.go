package grants

import (
	"bytes"
	"strings"
	"testing"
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
	} {
		got, err := KeptApplicationClassSelection(changed)
		if err != nil || bytes.Equal(got.Selector.Target, selection.Selector.Target) {
			t.Fatal(got, err)
		}
	}
	for _, changed := range []KeptApplicationClassTarget{
		{"comfyui", keep, GraphEditCommand, "destroy", enrollment},
		{"comfyui", keep, GraphEditCommand, "commit", enrollment},
		{"comfyui", keep, "graph.run", "edit", enrollment},
	} {
		if _, err := KeptApplicationClassSelection(changed); err == nil {
			t.Fatal("unapproved command or class admitted", changed)
		}
	}
	if _, err := DecodeKeptApplicationClassTarget(append([]byte(" "), selection.Selector.Target...)); err == nil {
		t.Fatal("noncanonical target admitted")
	}
}
