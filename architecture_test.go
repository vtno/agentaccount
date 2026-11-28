package agentaccount_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

type listedPackage struct {
	ImportPath string
	Imports    []string
}

func TestPackageImportBoundaries(t *testing.T) {
	command := exec.Command("go", "list", "-json", "./...")
	output, err := command.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			t.Fatalf("go list: %v\n%s", err, exit.Stderr)
		}
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	allowedDomainImports := map[string]map[string]bool{
		"money": {}, "party": {}, "tax": {"money": true},
		"masterdata": {"money": true, "tax": true, "party": true},
		"document":   {"money": true, "tax": true, "party": true},
		"purchase":   {"document": true, "money": true, "tax": true, "party": true},
		"sales":      {"document": true, "money": true, "tax": true, "party": true},
		"expense":    {"document": true, "money": true, "tax": true, "party": true},
		"payment":    {"document": true, "money": true},
		"accounting": {"document": true, "money": true, "tax": true, "party": true, "expense": true, "payment": true, "purchase": true, "sales": true},
	}
	checked := map[string]bool{}
	for decoder.More() {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err != nil {
			t.Fatal(err)
		}
		name := strings.TrimPrefix(pkg.ImportPath, "agentaccount")
		name = strings.TrimPrefix(name, "/")
		if strings.Contains(name, "/") {
			name = strings.Split(name, "/")[0]
		}
		for _, imported := range pkg.Imports {
			// fpdf provides pure-Go multilingual PDF output with embedded TTF assets, preserving static deployment.
			if !standardLibrary(imported) && !strings.HasPrefix(imported, "agentaccount/") &&
				!(pkg.ImportPath == "agentaccount/sqlite" && imported == "modernc.org/sqlite") &&
				!(pkg.ImportPath == "agentaccount/pdf" && imported == "github.com/go-pdf/fpdf") &&
				// Excelize provides pure-Go OOXML cell types, styles, merged cells, filters, and formula-safe strings.
				!(pkg.ImportPath == "agentaccount/xlsxexport" && imported == "github.com/xuri/excelize/v2") {
				t.Errorf("%s uses non-allowlisted external dependency %s", pkg.ImportPath, imported)
			}
		}
		allowed, isDomain := allowedDomainImports[name]
		if !isDomain || pkg.ImportPath != "agentaccount/"+name {
			continue
		}
		checked[name] = true
		for _, imported := range pkg.Imports {
			if strings.HasPrefix(imported, "agentaccount/") {
				dependency := strings.TrimPrefix(imported, "agentaccount/")
				if !allowed[dependency] {
					t.Errorf("%s imports disallowed internal package %s", pkg.ImportPath, imported)
				}
				if dependency == "accounting" || dependency == "sqlite" || dependency == "httpapi" || dependency == "agent" || strings.HasPrefix(dependency, "cmd/") {
					t.Errorf("domain %s imports adapter/coordinator %s", pkg.ImportPath, imported)
				}
			}
		}
	}
	for name := range allowedDomainImports {
		if !checked[name] {
			t.Errorf("architecture check did not find domain package %s", name)
		}
	}
}

func standardLibrary(path string) bool {
	first := strings.Split(path, "/")[0]
	return !strings.Contains(first, ".")
}
