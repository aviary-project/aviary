// Package docs tests that the documentation's reference names exactly the
// Supervisor's API requests and metrics. `make test-docs` runs it in a
// checkout, which has both the pages and the code.
package docs

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	reference  = "../../docs/src/content/docs/reference"
	supervisor = "../../supervisor/internal"
)

// found returns what the pattern captures in the files under directory whose
// paths end with ending, sorted and without duplicates. Go tests are skipped.
func found(t *testing.T, directory, ending string, pattern *regexp.Regexp) []string {
	t.Helper()
	var all []string
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ending) || strings.HasSuffix(path, "_test.go") {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range pattern.FindAllSubmatch(text, -1) {
			all = append(all, string(match[1]))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// same fails the test for each name that is only in the code or only in the
// pages.
func same(t *testing.T, kind string, code, pages []string) {
	t.Helper()
	if len(code) == 0 {
		t.Fatalf("found no %s in the code", kind)
	}
	for _, name := range code {
		if !slices.Contains(pages, name) {
			t.Errorf("the reference does not have the %s %s", kind, name)
		}
	}
	for _, name := range pages {
		if !slices.Contains(code, name) {
			t.Errorf("the reference has the %s %s, and the Supervisor does not", kind, name)
		}
	}
}

func TestRequests(t *testing.T) {
	const request = `((?:GET|POST|PUT|PATCH|DELETE) /v1/[a-z{}/-]+)`
	// The code and the pages name the parameters of a path differently.
	parameter := regexp.MustCompile(`\{[a-z]+\}`)
	unnamed := func(requests []string) []string {
		for i, each := range requests {
			requests[i] = parameter.ReplaceAllString(each, "{}")
		}
		slices.Sort(requests)
		return slices.Compact(requests)
	}
	api := filepath.Join(supervisor, "api")
	registered := found(t, api, "/api.go", regexp.MustCompile(`\.Handle\("`+request+`"`))
	// Each kind of what spaces hold has the same requests, and some are checked too.
	checked := found(t, api, "/api.go", regexp.MustCompile(`serveChecks\(mux, a, (\w+),`))
	declared := regexp.MustCompile(`^(\w+) = .+\n\tat: "([a-z-]+)"(?:.* named: "([a-z{}/]+)")?`)
	for _, line := range found(t, api, ".go", regexp.MustCompile(`var (\w+ = held\[.+\]\{\n\tat: .+)`)) {
		kind := declared.FindStringSubmatch(line)
		at := " /v1/spaces/{space}/" + kind[2]
		one := at + "/" + cmp.Or(kind[3], "{name}")
		registered = append(registered, "GET"+at, "GET"+one, "PUT"+one, "DELETE"+one)
		if slices.Contains(checked, kind[1]) {
			registered = append(registered, "POST"+at+"/check", "POST"+one+"/check")
		}
	}
	documented := found(t, filepath.Join(reference, "api"), ".md", regexp.MustCompile(request))
	same(t, "request", unnamed(registered), unnamed(documented))
}

// The reference has every field of the resources that declare what spaces hold.
func TestResources(t *testing.T) {
	page, err := os.ReadFile(filepath.Join(reference, "resources.md"))
	if err != nil {
		t.Fatal(err)
	}
	fields := found(t, filepath.Join(supervisor, "spaces"), "kinds.go", regexp.MustCompile("`json:\"([A-Za-z0-9]+)\"`"))
	if len(fields) == 0 {
		t.Fatal("found no fields of the resources in the code")
	}
	for _, field := range fields {
		if !strings.Contains(string(page), field+":") {
			t.Errorf("the reference does not have the field %s", field)
		}
	}
}

func TestMetrics(t *testing.T) {
	const metric = `(aviary_[a-z_]+)`
	served := found(t, filepath.Join(supervisor, "metrics"), ".go", regexp.MustCompile(`"`+metric+`"`))
	documented := found(t, reference, "/metrics.md", regexp.MustCompile(metric))
	same(t, "metric", served, documented)
}
