package theme

import (
	"os"
	"path/filepath"
	"testing"
)

// Theme.qml совпадает с палитрой: оттенки меняются только здесь.
func TestThemeQML(t *testing.T) {
	path := filepath.Join("..", "..", QMLFile)
	if os.Getenv("MAGICOS_UPDATE") != "" {
		if err := os.WriteFile(path, []byte(QML()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != QML() {
		t.Fatalf("%s is out of date: MAGICOS_UPDATE=1 go test ./internal/theme", QMLFile)
	}
}
