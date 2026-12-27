package board

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestToolEditsGeometricShapesAndLines(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "board.mindplane"), "")
	if err != nil {
		t.Fatal(err)
	}
	black, orange, solid := "black", "orange", "solid"
	w, h, left, up, rotation := 12.0, 24.0, -45.0, -25.0, 1.57
	first, err := store.ApplyTool(ToolEdit{
		Action: "create", Kind: "ellipse", Width: &w, Height: &w, Color: &black, Fill: &solid,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.ApplyTool(ToolEdit{
		Revision: first.Revision, Action: "create", Kind: "triangle", Width: &w, Height: &h, Color: &orange, Rotation: &rotation,
	})
	if err != nil {
		t.Fatal(err)
	}
	third, err := store.ApplyTool(ToolEdit{
		Revision: second.Revision, Action: "create", Kind: "line", Width: &left, Height: &up,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyTool(ToolEdit{Revision: third.Revision, Action: "update", ID: third.ID, Fill: &solid}); err == nil {
		t.Fatal("non-geometric shapes must reject fill edits")
	}
	updated, err := store.ApplyTool(ToolEdit{Revision: third.Revision, Action: "update", ID: second.ID, Fill: &solid})
	if err != nil {
		t.Fatal(err)
	}

	read := func(id string) toolShape {
		t.Helper()
		var shape toolShape
		if err := json.Unmarshal(store.state.Drawing.Document.Store[id], &shape); err != nil {
			t.Fatal(err)
		}
		return shape
	}
	if ellipse := read(first.ID); ellipse.Type != "geo" || ellipse.Props["geo"] != "ellipse" ||
		ellipse.Props["color"] != "black" || ellipse.Props["fill"] != "solid" {
		t.Fatalf("invalid ellipse: %+v", ellipse)
	}
	if triangle := read(updated.ID); triangle.Type != "geo" || triangle.Props["geo"] != "triangle" ||
		triangle.Props["color"] != "orange" || triangle.Props["fill"] != "solid" || triangle.Rot != rotation {
		t.Fatalf("invalid triangle: %+v", triangle)
	}
	if line := read(third.ID); line.Type != "line" || line.Props["dx"] != left || line.Props["dy"] != up {
		t.Fatalf("invalid line: %+v", line)
	}
}
