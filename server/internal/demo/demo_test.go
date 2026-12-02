package demo

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nicod3mo/First-Good-File/server/internal/recipe"
)

// repoDemo is the repository's demo/ directory, seen from this package.
var repoDemo = filepath.Join("..", "..", "..", "demo")

func TestEmbeddedCopiesEqualRepositoryDemo(t *testing.T) {
	if _, err := os.Stat(repoDemo); errors.Is(err, fs.ErrNotExist) {
		// Only possible when the module is built without the rest of the
		// repository (e.g. a container that copies server/ alone). CI runs
		// this test from a full checkout.
		t.Skipf("%s not found; run from a full checkout to compare the demo copies", repoDemo)
	}
	for name, embedded := range map[string][]byte{"stock.csv": []byte(CSV), "recipe.json": Recipe} {
		want, err := os.ReadFile(filepath.Join(repoDemo, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(embedded, want) {
			t.Errorf("server/internal/demo/%s differs from demo/%s; copy demo/%s over it", name, name, name)
		}
	}
}

func TestDemoFileMatchesItsRecipe(t *testing.T) {
	if strings.Contains(CSV, "\r") {
		t.Error("stock.csv must use LF line endings")
	}
	records, err := csv.NewReader(strings.NewReader(CSV)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 7 {
		t.Fatalf("stock.csv has %d records; want a header and six rows", len(records))
	}
	headers := records[0]
	r, err := recipe.Validate(Recipe, headers)
	if err != nil {
		t.Fatalf("the demo recipe does not validate against the demo headers: %v", err)
	}
	if r.Bindings != (recipe.Bindings{SKU: "Item Code", Cases: "Cases", UnitsPerCase: "Pack Size"}) {
		t.Errorf("bindings = %+v", r.Bindings)
	}
	if len(r.Steps) != 4 || len(r.Instructions) != 4 {
		t.Errorf("recipe has %d steps and %d instructions; want 4 and 4", len(r.Steps), len(r.Instructions))
	}
}
