// Package docs tests that the documentation's reference names exactly the
// Supervisor's API requests and metrics and the chart's values, and that what
// leads to the site leads to its pages. `make test-docs` runs it in a checkout,
// which has both the pages and the code, after it has built the site.
package docs

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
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
			t.Errorf("the reference has the %s %s, and the code does not", kind, name)
		}
	}
}

// The build of the site checks only the links between its pages. Other documents of the
// repository lead there from outside, and an A2A extension is named by the address of its
// page.
func TestSite(t *testing.T) {
	address := regexp.MustCompile(`https://aviary-project\.dev/([a-z0-9/-]+(?:#[a-z0-9-]+)?)`)
	links := append(found(t, filepath.Join(supervisor, "api"), ".go", address), found(t, "../../cli/internal/tui", ".go", address)...)
	if len(links) == 0 {
		t.Fatal("found no addresses of extensions")
	}
	for name, link := range map[string]*regexp.Regexp{
		"README.md":       address,
		"CONTRIBUTING.md": regexp.MustCompile(`\]\(docs/src/content/docs/([^)]+)\)`),
		"docs/README.md":  regexp.MustCompile(`\]\(src/content/docs/([^)]+)\)`),
	} {
		text, err := os.ReadFile(filepath.Join("../..", name))
		if err != nil {
			t.Fatal(err)
		}
		led := link.FindAllStringSubmatch(string(text), -1)
		if len(led) == 0 {
			t.Errorf("found no links to the site in %s", name)
		}
		for _, match := range led {
			links = append(links, strings.Replace(match[1], ".md", "", 1))
		}
	}
	for _, link := range links {
		path, heading, _ := strings.Cut(link, "#")
		page, err := os.ReadFile(filepath.Join("../../docs/dist", path, "index.html"))
		if err != nil || heading != "" && !strings.Contains(string(page), `id="`+heading+`"`) {
			t.Errorf("the site has no %s: %v", link, err)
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

// The reference has every value of the chart with its default, and no other value. A row
// can describe an object as a whole, such as the resources of a pod.
func TestValues(t *testing.T) {
	text, err := os.ReadFile("../../deploy/charts/aviary/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := yaml.Unmarshal(text, &values); err != nil {
		t.Fatal(err)
	}
	var documented, served []string
	defaults := map[string]any{}
	for _, row := range found(t, reference, "/configuration.md", regexp.MustCompile("(?m)^\\| (`[a-zA-Z]+\\.[a-zA-Z.]+` \\| `[^|]+`) \\|")) {
		path, text, _ := strings.Cut(strings.Trim(row, "`"), "` | `")
		// The fields of an object can be apart: `requests: {cpu: 100m}`, `limits: {memory: 1Gi}`.
		if text = strings.ReplaceAll(text, "`, `", ", "); strings.Contains(text, ": ") && text[0] != '{' {
			text = "{" + text + "}"
		}
		var value any
		if err := yaml.Unmarshal([]byte(text), &value); err != nil {
			t.Errorf("the default of %s: %v", path, err)
		}
		documented, defaults[path] = append(documented, path), value
	}
	var walk func(path string, value any)
	walk = func(path string, value any) {
		told, ok := defaults[path]
		if fields, _ := value.(map[string]any); !ok && len(fields) > 0 {
			for name, field := range fields {
				walk(strings.TrimPrefix(path+"."+name, "."), field)
			}
			return
		}
		served = append(served, path)
		if ok && !reflect.DeepEqual(told, value) {
			t.Errorf("the reference has the default %v for %s, and the chart has %v", told, path, value)
		}
	}
	walk("", values)
	same(t, "value", served, documented)
}

// The spaces that are declared for the local cluster have only fields that the resources
// have.
func TestDeclaredSpaces(t *testing.T) {
	fields := found(t, filepath.Join(supervisor, "spaces"), "kinds.go", regexp.MustCompile("`json:\"([A-Za-z0-9]+)\"`"))
	fields = append(fields, "apiVersion", "kind", "metadata", "name", "namespace", "spec", "editable")
	for _, field := range found(t, "../../hack/kind", "-space.yaml", regexp.MustCompile(`(?m)^ *([A-Za-z0-9]+):`)) {
		if !slices.Contains(fields, field) {
			t.Errorf("a space of hack/kind has the field %s, and no resource does", field)
		}
	}
}

// A client that names an extension of A2A as the Supervisor does not is not understood, and
// is not told.
func TestExtensions(t *testing.T) {
	const at = `https://aviary-project\.dev/reference/extensions/([a-z]+/v[0-9]+)`
	served := found(t, filepath.Join(supervisor, "api"), ".go", regexp.MustCompile(`"`+at+`"`))
	same(t, "extension", served, found(t, filepath.Join(reference, "extensions"), ".md", regexp.MustCompile("URI \\| `"+at+"`")))
	if used := found(t, "../../app/src/client", "/a2a.ts", regexp.MustCompile(`"`+at+`"`)); !slices.Equal(used, served) {
		t.Errorf("the app uses the extensions %v, and the Supervisor has %v", used, served)
	}
}

func TestMetrics(t *testing.T) {
	const metric = `(aviary_[a-z_]+)`
	served := found(t, filepath.Join(supervisor, "metrics"), ".go", regexp.MustCompile(`"`+metric+`"`))
	documented := found(t, reference, "/metrics.md", regexp.MustCompile(metric))
	same(t, "metric", served, documented)
}

// The dashboards chart what there is, and the Prometheus of the local cluster keeps
// what they chart.
func TestDashboards(t *testing.T) {
	served := found(t, filepath.Join(supervisor, "metrics"), ".go", regexp.MustCompile(`"(aviary_[a-z_]+)"`))
	config, err := os.ReadFile("../../hack/kind/prometheus.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var kept []*regexp.Regexp
	// A backslash joins the lines of a long expression.
	joined := regexp.MustCompile(`\\\r?\n +`).ReplaceAllString(string(config), "")
	for _, line := range regexp.MustCompile(`(?m)\[__name__\]\r?\n +regex: "?([^"\r\n]+)"?\r?$`).FindAllStringSubmatch(joined, -1) {
		kept = append(kept, regexp.MustCompile("^(?:"+line[1]+")$"))
	}
	charted := found(t, "../../deploy/grafana", ".json", regexp.MustCompile(`\b([a-z][a-z_]+)\{[a-z_]+=~?\\"`))
	if len(kept) == 0 || len(charted) == 0 {
		t.Fatalf("found %d expressions of the metrics to keep, and %d metrics in the dashboards", len(kept), len(charted))
	}
	for _, series := range charted {
		// Prometheus itself makes up, about each scrape.
		if series == "up" {
			continue
		}
		metric := regexp.MustCompile("_(bucket|count|sum)$").ReplaceAllString(series, "")
		if strings.HasPrefix(series, "aviary_") && !slices.Contains(served, metric) {
			t.Errorf("a dashboard charts %s, which no pod serves", series)
		}
		if !slices.ContainsFunc(kept, func(keep *regexp.Regexp) bool { return keep.MatchString(series) }) {
			t.Errorf("a dashboard charts %s, which hack/kind/prometheus.yaml drops", series)
		}
	}
}
