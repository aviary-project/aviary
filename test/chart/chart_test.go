// Package chart tests the objects that the chart renders. `make test-chart`
// renders the chart with several sets of values, among them the files in
// this directory, and sets AVIARY_TEST_RENDERED to the output's directory.
package chart

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/api/resource"
)

// chart returns the objects rendered from the named values.
func chart(t *testing.T, values string) []map[string]any {
	t.Helper()
	directory := os.Getenv("AVIARY_TEST_RENDERED")
	if directory == "" {
		t.Fatal("AVIARY_TEST_RENDERED is not set: run the tests with `make test-chart`")
	}
	file, err := os.Open(filepath.Join(directory, values+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var objects []map[string]any
	documents := yaml.NewDecoder(file)
	for {
		var object map[string]any
		err := documents.Decode(&object)
		if errors.Is(err, io.EOF) {
			return objects
		}
		if err != nil {
			t.Fatal(err)
		}
		if object != nil {
			objects = append(objects, object)
		}
	}
}

// release is the namespace of the release that make test-chart renders. An
// object without a namespace is in it.
const release = "aviary-system"

// find returns the object with the kind and name, in the namespace if one is
// given, or nil.
func find(objects []map[string]any, kind, name string, namespace ...string) map[string]any {
	for _, object := range objects {
		in, _ := at(object, "metadata", "namespace").(string)
		if in == "" {
			in = release
		}
		if object["kind"] == kind && at(object, "metadata", "name") == name && (len(namespace) == 0 || in == namespace[0]) {
			return object
		}
	}
	return nil
}

// at returns the value at path, which is made of field names and list
// indexes, or nil if there is none.
func at(value any, path ...any) any {
	for _, step := range path {
		switch step := step.(type) {
		case string:
			fields, _ := value.(map[string]any)
			value = fields[step]
		case int:
			items, _ := value.([]any)
			if step >= len(items) {
				return nil
			}
			value = items[step]
		}
	}
	return value
}

// named returns the item of list whose name field is name, or nil.
func named(list any, name string) any {
	items, _ := list.([]any)
	for _, item := range items {
		if at(item, "name") == name {
			return item
		}
	}
	return nil
}

// images returns the images that the objects run, each once, in order.
func images(t *testing.T, objects []map[string]any) []string {
	t.Helper()
	found := map[string]bool{}
	var look func(value any)
	look = func(value any) {
		switch value := value.(type) {
		case []any:
			for _, item := range value {
				look(item)
			}
		case map[string]any:
			for name, item := range value {
				if image, ok := item.(string); ok && (name == "image" || name == "workerImage") {
					found[image] = true
				}
				look(item)
			}
		}
	}
	for _, object := range objects {
		look(object)
	}
	// The Supervisors have those of the sandboxes.
	settings := variables(container(find(objects, "Deployment", "aviary-supervisor"), "supervisor"))
	var builtins map[string]any
	if err := json.Unmarshal([]byte(settings["AVIARY_SANDBOX_BUILTINS"]), &builtins); err != nil {
		t.Fatal(err)
	}
	look(builtins)
	found[settings["AVIARY_RUNNER_IMAGE"]] = true
	return slices.Sorted(maps.Keys(found))
}

// container returns the container or init container of a workload by name.
func container(workload map[string]any, name string) any {
	pod := at(workload, "spec", "template", "spec")
	if found := named(at(pod, "containers"), name); found != nil {
		return found
	}
	return named(at(pod, "initContainers"), name)
}

func args(container any) []string {
	var list []string
	items, _ := at(container, "args").([]any)
	for _, arg := range items {
		list = append(list, arg.(string))
	}
	return list
}

// variables returns the environment of a container: a value, or the Secret
// and key that it comes from.
func variables(container any) map[string]string {
	list := map[string]string{}
	items, _ := at(container, "env").([]any)
	for _, variable := range items {
		name := at(variable, "name").(string)
		if value, ok := at(variable, "value").(string); ok {
			list[name] = value
		} else if secret := at(variable, "valueFrom", "secretKeyRef"); secret != nil {
			list[name] = "secret " + at(secret, "name").(string) + " " + at(secret, "key").(string)
		}
	}
	return list
}

// The chart of a release runs the images that it lists, all of them by their digests, and
// takes them from the mirrors of their registries where the values name some.
func TestImages(t *testing.T) {
	list, err := os.ReadFile(filepath.Join(os.Getenv("AVIARY_TEST_RENDERED"), "images.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var listed map[string]string
	if err := yaml.Unmarshal(list, &listed); err != nil {
		t.Fatal(err)
	}
	digest := regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	for name, image := range listed {
		if !digest.MatchString(image) {
			t.Errorf("the image %s is listed as %s, without its digest", name, image)
		}
	}
	mirror := strings.NewReplacer("docker.io/", "mirror.example.com/docker-hub/", "ghcr.io/", "mirror.example.com:5000/")
	for values, at := range map[string]*strings.Replacer{"default": strings.NewReplacer(), "mirrored": mirror} {
		var want []string
		for _, image := range listed {
			want = append(want, at.Replace(image))
		}
		slices.Sort(want)
		if got := images(t, chart(t, values)); !slices.Equal(got, want) {
			t.Errorf("%s: the chart runs\n%s\nwant those listed\n%s", values, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// Without values, all pods fit on one node with 4 CPUs and 8 GiB of memory, of which the
// cluster's own take one CPU and a GiB.
func TestFitsOnASmallMachine(t *testing.T) {
	// asked returns what each of the containers requests, in thousandths.
	asked := func(containers any, name string) []int64 {
		requests := []int64{0}
		items, _ := containers.([]any)
		for _, container := range items {
			if request := at(container, "resources", "requests", name); request != nil {
				quantity := resource.MustParse(fmt.Sprint(request))
				requests = append(requests, quantity.MilliValue())
			}
		}
		return requests
	}
	for name, most := range map[string]int64{"cpu": 3, "memory": 7 << 30} {
		var total int64
		for _, object := range chart(t, "default") {
			pod := at(object, "spec", "template", "spec")
			switch object["kind"] {
			case "WorkerPool":
				pod = map[string]any{"containers": []any{at(object, "spec", "template")}}
			case "Deployment", "StatefulSet", "DaemonSet":
			default:
				continue
			}
			replicas, given := at(object, "spec", "replicas").(int)
			if !given {
				replicas = 1
			}
			// The first containers of a pod run before the others, one at a time.
			var together int64
			for _, request := range asked(at(pod, "containers"), name) {
				together += request
			}
			total += int64(replicas) * max(together, slices.Max(asked(at(pod, "initContainers"), name)))
		}
		if total == 0 || total > most*1000 {
			t.Errorf("the pods request %s %d, want at most %d", name, total/1000, most)
		}
	}
}

func TestSupervisorAvailability(t *testing.T) {
	for _, values := range []string{"default", "set"} {
		objects := chart(t, values)
		deployment := find(objects, "Deployment", "aviary-supervisor")
		pod := at(deployment, "spec", "template", "spec")
		supervisor := container(deployment, "supervisor")
		for probe, path := range map[string]string{"startupProbe": "/healthz", "readinessProbe": "/readyz", "livenessProbe": "/healthz"} {
			get := at(supervisor, probe, "httpGet")
			if at(get, "path") != path || at(get, "port") != "http" {
				t.Errorf("%s: %s = %v", values, probe, get)
			}
		}
		roll := at(deployment, "spec", "strategy", "rollingUpdate")
		if at(roll, "maxUnavailable") != 0 || at(roll, "maxSurge") != 1 {
			t.Errorf("%s: rolling update = %v", values, roll)
		}
		budget := find(objects, "PodDisruptionBudget", "aviary-supervisor")
		spread := at(pod, "topologySpreadConstraints", 0)
		if values == "default" {
			if budget != nil || spread != nil {
				t.Error("a single Supervisor has a disruption budget or spread constraints")
			}
			continue
		}
		selector := at(deployment, "spec", "selector")
		if at(budget, "spec", "maxUnavailable") != 1 || !reflect.DeepEqual(at(budget, "spec", "selector"), selector) {
			t.Errorf("Supervisor disruption budget = %v", budget)
		}
		if at(spread, "topologyKey") != "kubernetes.io/hostname" || at(spread, "maxSkew") != 1 ||
			at(spread, "matchLabelKeys", 0) != "pod-template-hash" ||
			at(spread, "whenUnsatisfiable") != "ScheduleAnyway" || !reflect.DeepEqual(at(spread, "labelSelector"), selector) {
			t.Errorf("Supervisor spread = %v", spread)
		}
	}
}

func TestSupervisorSettings(t *testing.T) {
	for _, test := range []struct {
		values string
		want   map[string]string
	}{
		{values: "default", want: map[string]string{
			"AVIARY_DATABASE_URL":                   "secret aviary-database aviary",
			"AVIARY_EVENTS_URL":                     "secret aviary-events uri",
			"AVIARY_EVENTS_RETENTION_SECONDS":       "3600",
			"AVIARY_API_URL":                        "",
			"AVIARY_AUTH_ISSUERS":                   "[]",
			"AVIARY_AUTH_ADMINS":                    `{"groups":[],"users":[]}`,
			"AVIARY_AUTH_SIGN_IN_SECONDS":           "2592000",
			"AVIARY_AUTH_PERSONAL_TOKENS":           "true",
			"AVIARY_SPACES_EDITABLE":                "true",
			"AVIARY_AUDIT_RETENTION_SECONDS":        "31536000",
			"AVIARY_AUTH_USER_TOKEN_HOSTS":          "[]",
			"AVIARY_AUTH_CLI":                       `{"clientId":"","issuer":"","scopes":["openid","offline_access"]}`,
			"AVIARY_ENCRYPTION_KEYS":                "/var/run/aviary/encryption",
			"AVIARY_ENCRYPTION_KEY":                 "k1",
			"AVIARY_SANDBOX_BUILTINS":               `{"codex":{"image":"ghcr.io/aviary-project/aviary-harness-codex:v0.0.0-test@sha256:3333333333333333333333333333333333333333333333333333333333333333","resources":{"limits":{"cpu":"2","memory":"2Gi"}}}}`,
			"AVIARY_SANDBOX_REGISTRIES":             "[]",
			"AVIARY_RUNNER_IMAGE":                   "ghcr.io/aviary-project/aviary-runner:v0.0.0-test@sha256:4444444444444444444444444444444444444444444444444444444444444444",
			"AVIARY_RUNNER_BATCH_MILLISECONDS":      "50",
			"AVIARY_SANDBOX_ATESPACE":               "aviary",
			"AVIARY_SANDBOX_POOL":                   `{"aviary-project.dev/pool":"aviary-system"}`,
			"AVIARY_SANDBOX_IDLE_SECONDS":           "300",
			"AVIARY_SANDBOX_RETENTION_SECONDS":      "0",
			"AVIARY_SANDBOX_HOSTS":                  `["https://*","http://*"]`,
			"AVIARY_SANDBOX_ANY_HTTP_PORT":          "false",
			"AVIARY_SANDBOX_LOCALHOST":              "",
			"AVIARY_MAX_QUEUED_TURNS":               "500",
			"AVIARY_MAX_QUEUED_TURNS_PER_SENDER":    "100",
			"AVIARY_MAX_ACTIVE_SESSIONS":            "0",
			"AVIARY_MAX_ACTIVE_SESSIONS_PER_SENDER": "10",
			"AVIARY_STORAGE_ACTIONS_PER_MINUTE":     "1024",
			"AVIARY_STORAGE_BYTES_PER_MINUTE":       "1073741824",
			"AVIARY_MAX_RECORD_BYTES_PER_SENDER":    "0",
			"AVIARY_MAX_FILE_BYTES_PER_SENDER":      "0",
			"AVIARY_MAX_QUEUE_WAIT_SECONDS":         "3600",
			"AVIARY_MAX_STARTUP_SECONDS":            "600",
			"AVIARY_MAX_TURN_SECONDS":               "0",
			"AVIARY_MAX_STALL_SECONDS":              "3600",
			"AVIARY_MAX_MESSAGE_BYTES":              "8388608",
			"AVIARY_MAX_FILE_BYTES":                 "536870912",
			"AVIARY_UNNAMED_FILE_SECONDS":           "86400",
			"AVIARY_SUBSTRATE_EGRESS_GATEWAY":       "spiffe://cluster.local/ns/ate-system/sa/atenet-egress",
		}},
		{values: "set", want: map[string]string{
			"AVIARY_EVENTS_RETENTION_SECONDS": "1",
			"AVIARY_API_URL":                  "https://api.aviary.example.com",
			"AVIARY_AUTH_ISSUERS": `[{"audiences":["aviary"],"url":"https://idp.example.com/realms/company"},` +
				`{"claims":{"username":"email"},"name":"Partner","prefix":"partner:","replaces":"https://old.example.com","url":"https://partner.example.com"}]`,
			"AVIARY_AUTH_ADMINS":             `{"groups":["aviary-admins"],"users":[]}`,
			"AVIARY_AUTH_SIGN_IN_SECONDS":    "604800",
			"AVIARY_AUTH_PERSONAL_TOKENS":    "false",
			"AVIARY_SPACES_EDITABLE":         "false",
			"AVIARY_AUDIT_RETENTION_SECONDS": "0",
			"AVIARY_ENCRYPTION_KEYS":         "/var/run/aviary/encryption",
			"AVIARY_AUTH_USER_TOKEN_HOSTS":   `["https://ai-gateway.example.com"]`,
			"AVIARY_AUTH_CLI":                `{"clientId":"aviary-cli","issuer":"https://idp.example.com/realms/company","scopes":["openid","offline_access"]}`,
			"AVIARY_ENCRYPTION_KEY":          "k2",
			// One more leaves the release's. One without resources has the sandboxes',
			// and one with some has the rest of the sandboxes'.
			"AVIARY_SANDBOX_BUILTINS": `{"codex":{"image":"ghcr.io/aviary-project/aviary-harness-codex:v0.0.0-test@sha256:3333333333333333333333333333333333333333333333333333333333333333",` +
				`"resources":{"limits":{"cpu":"1","memory":"1Gi"}}},` +
				`"opencode":{"image":"registry.example.com/aviary-harness-opencode@sha256:2222222222222222222222222222222222222222222222222222222222222222",` +
				`"resources":{"limits":{"cpu":"1","memory":"8Gi"}}}}`,
			"AVIARY_SANDBOX_REGISTRIES":             `["ghcr.io/our-org","registry.example.com:5000"]`,
			"AVIARY_RUNNER_IMAGE":                   "registry.example.com/aviary-runner@sha256:5555555555555555555555555555555555555555555555555555555555555555",
			"AVIARY_RUNNER_BATCH_MILLISECONDS":      "47",
			"AVIARY_SANDBOX_ATESPACE":               "team-a",
			"AVIARY_SANDBOX_IDLE_SECONDS":           "0",
			"AVIARY_SANDBOX_RETENTION_SECONDS":      "604800",
			"AVIARY_SANDBOX_HOSTS":                  `["https://llm.example.com","https://*.packages.example.com","https://git.example.com:8443"]`,
			"AVIARY_SANDBOX_ANY_HTTP_PORT":          "true",
			"AVIARY_SANDBOX_LOCALHOST":              "host.example.com",
			"AVIARY_SANDBOX_COMPUTER":               "host.example.com:15443",
			"AVIARY_MAX_QUEUED_TURNS":               "11",
			"AVIARY_MAX_QUEUED_TURNS_PER_SENDER":    "0",
			"AVIARY_MAX_ACTIVE_SESSIONS":            "17",
			"AVIARY_MAX_ACTIVE_SESSIONS_PER_SENDER": "7",
			"AVIARY_STORAGE_ACTIONS_PER_MINUTE":     "0",
			"AVIARY_STORAGE_BYTES_PER_MINUTE":       "211",
			"AVIARY_MAX_RECORD_BYTES_PER_SENDER":    "223",
			"AVIARY_MAX_FILE_BYTES_PER_SENDER":      "227",
			"AVIARY_MAX_QUEUE_WAIT_SECONDS":         "13",
			"AVIARY_MAX_STARTUP_SECONDS":            "17",
			"AVIARY_MAX_TURN_SECONDS":               "5400",
			"AVIARY_MAX_STALL_SECONDS":              "19",
			"AVIARY_MAX_MESSAGE_BYTES":              "37",
			"AVIARY_MAX_FILE_BYTES":                 "41",
			"AVIARY_UNNAMED_FILE_SECONDS":           "43",
		}},
		{values: "external", want: map[string]string{
			"AVIARY_DATABASE_URL":     "secret database aviary",
			"AVIARY_EVENTS_URL":       "secret events uri",
			"AVIARY_SANDBOX_BUILTINS": "{}",
		}},
	} {
		objects := chart(t, test.values)
		supervisor := find(objects, "Deployment", "aviary-supervisor")
		settings := variables(container(supervisor, "supervisor"))
		for name, value := range test.want {
			if settings[name] != value {
				t.Errorf("%s: Supervisor env %s = %q, want %q", test.values, name, settings[name], value)
			}
		}
		// The schema is migrated before the Supervisor starts.
		migrate := container(supervisor, "migrate")
		if !slices.Equal(args(migrate), []string{"migrate"}) || variables(migrate)["AVIARY_DATABASE_URL"] != settings["AVIARY_DATABASE_URL"] {
			t.Errorf("%s: migrate container = %v", test.values, migrate)
		}
	}

	objects := chart(t, "set")
	if replicas := at(find(objects, "Deployment", "aviary-supervisor"), "spec", "replicas"); replicas != 3 {
		t.Errorf("Supervisor replicas = %v, want 3", replicas)
	}
	if find(objects, "Deployment", "aviary-state-metrics") != nil {
		t.Error("the state metrics are served although the values turn them off")
	}
	pool := find(objects, "WorkerPool", "aviary", "aviary-runtime")
	if at(pool, "spec", "replicas") != 5 || at(pool, "spec", "workerImage") != "registry.example.com/ateworker-gvisor:ours" ||
		at(pool, "metadata", "labels", "aviary-project.dev/pool") != "aviary-system" ||
		at(pool, "spec", "template", "resources", "limits", "memory") != "64Gi" {
		t.Errorf("worker pool = %v", pool)
	}
}

// The Supervisors read the master keys and the encryption keys in the Secrets that the
// values name, or else in those that a Job creates in the release's namespace. The Job can
// do nothing else, and has another name if it is to create others, since a Job does not
// change.
func TestOwnKeys(t *testing.T) {
	jobs := map[string]bool{}
	for _, test := range []struct {
		values, master, encryption string
		made                       []string
	}{
		{"default", "aviary-master-key", "aviary-encryption", []string{"aviary-master-key/key=master", "aviary-encryption/k1=encryption"}},
		{"rotated", "aviary-master-key", "aviary-encryption", []string{"aviary-master-key/key=master", "aviary-encryption/k2=encryption"}},
		{"set", "master-keys", "keys", nil},
	} {
		objects := chart(t, test.values)
		supervisor := find(objects, "Deployment", "aviary-supervisor")
		settings := variables(container(supervisor, "supervisor"))
		for name, want := range map[string]struct{ secret, path string }{
			"master-keys": {test.master, settings["AVIARY_MASTER_KEYS"]}, "encryption": {test.encryption, settings["AVIARY_ENCRYPTION_KEYS"]},
		} {
			volume := named(at(supervisor, "spec", "template", "spec", "volumes"), name)
			mount := named(at(container(supervisor, "supervisor"), "volumeMounts"), name)
			if at(volume, "secret", "secretName") != want.secret || at(mount, "readOnly") != true || at(mount, "mountPath") != want.path {
				t.Errorf("%s: %s = %v at %v, want the Secret %s at %s", test.values, name, volume, mount, want.secret, want.path)
			}
		}
		var job map[string]any
		for _, object := range objects {
			if name, _ := at(object, "metadata", "name").(string); object["kind"] == "Job" && strings.HasPrefix(name, "aviary-keys-") {
				job = object
				if jobs[name] {
					t.Errorf("%s: the Job %s has the name of one that creates others", test.values, name)
				}
				jobs[name] = true
			}
		}
		if test.made == nil {
			if job != nil || find(objects, "Role", "aviary-keys") != nil {
				t.Errorf("%s: the chart makes keys although the values name their Secrets", test.values)
			}
			continue
		}
		creates := container(job, "keys")
		if !slices.Equal(args(creates), append([]string{"keys"}, test.made...)) || at(creates, "image") != at(container(supervisor, "supervisor"), "image") ||
			at(job, "spec", "template", "spec", "serviceAccountName") != "aviary-keys" {
			t.Errorf("%s: the Job of the keys = %v", test.values, job)
		}
		rules := at(find(objects, "Role", "aviary-keys", release), "rules")
		if !reflect.DeepEqual(rules, []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "verbs": []any{"create"}}}) {
			t.Errorf("%s: the Job of the keys may %v, want only to create Secrets", test.values, rules)
		}
	}
}

// Before helm uninstall removes everything at once, a Job removes the workers of the chart and
// their SandboxConfig, and reads in the database what is not stored yet. It can do nothing else.
func TestRemoval(t *testing.T) {
	objects := chart(t, "default")
	var job map[string]any
	for _, object := range objects {
		if name, _ := at(object, "metadata", "name").(string); object["kind"] == "Job" && strings.HasPrefix(name, "aviary-removal-") {
			job = object
		}
	}
	asked := args(container(job, "removal"))
	if len(asked) != 3 || asked[0] != "remove-workers" || at(job, "metadata", "annotations", "helm.sh/hook") != "pre-delete" ||
		at(job, "spec", "template", "spec", "serviceAccountName") != "aviary-removal" ||
		variables(container(job, "removal"))["AVIARY_DATABASE_URL"] != "secret aviary-database aviary" {
		t.Fatalf("the Job of the removal = %v", job)
	}
	namespace, pool, _ := strings.Cut(asked[1], "/")
	if find(objects, "WorkerPool", pool, namespace) == nil || find(objects, "SandboxConfig", asked[2]) == nil {
		t.Errorf("the chart has no WorkerPool %s or no SandboxConfig %s", asked[1], asked[2])
	}
	may := func(group, resource string, verbs []any, names ...any) map[string]any {
		rule := map[string]any{"apiGroups": []any{group}, "resources": []any{resource}, "verbs": verbs}
		if len(names) > 0 {
			rule["resourceNames"] = names
		}
		return rule
	}
	for _, test := range []struct {
		role map[string]any
		want []any
	}{
		{find(objects, "Role", "aviary-removal", namespace), []any{may("ate.dev", "workerpools", []any{"get", "delete"}, pool), may("", "pods", []any{"list"})}},
		{find(objects, "ClusterRole", "aviary-removal"), []any{may("ate.dev", "sandboxconfigs", []any{"get", "delete"}, asked[2])}},
	} {
		if rules := at(test.role, "rules"); !reflect.DeepEqual(rules, test.want) {
			t.Errorf("the Job of the removal may %v, want %v", rules, test.want)
		}
	}
}

// A sandbox can only be let to a host by its name, so the chart gives one to an address in
// egress.localhost.
func TestLocalhost(t *testing.T) {
	objects := chart(t, "local")
	service, slice := find(objects, "Service", "aviary-localhost", release), find(objects, "EndpointSlice", "aviary-localhost", release)
	if at(service, "spec", "clusterIP") != "None" || at(slice, "endpoints", 0, "addresses", 0) != "192.0.2.1" ||
		at(slice, "metadata", "labels", "kubernetes.io/service-name") != "aviary-localhost" {
		t.Errorf("the name of the address is %v and %v", service, slice)
	}
	settings := variables(container(find(objects, "Deployment", "aviary-supervisor"), "supervisor"))
	if name := "aviary-localhost." + release + ".svc.cluster.local"; settings["AVIARY_SANDBOX_LOCALHOST"] != name {
		t.Errorf("the sandboxes' localhost is %q, want %s", settings["AVIARY_SANDBOX_LOCALHOST"], name)
	}
	if at, set := settings["AVIARY_SANDBOX_COMPUTER"]; set {
		t.Errorf("sandboxes reach the ports of a computer at %q, which only the desktop app has them do", at)
	}
	if service := find(chart(t, "set"), "Service", "aviary-localhost"); service != nil {
		t.Errorf("a host that has a name got another: %v", service)
	}
}

// For the desktop app, whose sessions work in folders, Substrate takes external volumes, and
// its API server, and nobody else, reaches the port at which the Supervisors tell it the
// folders. Nothing of that is there otherwise.
func TestFolders(t *testing.T) {
	for values, folders := range map[string]bool{"default": false, "set": true} {
		objects := chart(t, values)
		supervisor := container(find(objects, "Deployment", "aviary-supervisor"), "supervisor")
		settings := variables(supervisor)
		service := named(at(find(objects, "Service", "aviary-supervisor"), "spec", "ports"), "folders")
		var callers []any
		rules, _ := at(find(objects, "NetworkPolicy", "aviary-supervisor", release), "spec", "ingress").([]any)
		for _, rule := range rules {
			if at(rule, "ports", 0, "port") == 50052 {
				callers = append(callers, at(rule, "from", 0, "podSelector", "matchLabels", "app"))
			}
		}
		previews := slices.Contains(args(container(find(objects, "Deployment", "ate-api-server", "ate-system"), "ate-api-server")), "--preview=ExternalVolumes")
		if !folders {
			if _, set := settings["AVIARY_FOLDERS_ADDRESS"]; set || named(at(supervisor, "ports"), "folders") != nil || service != nil || callers != nil || previews {
				t.Errorf("%s: folders are on: %v, %v, %v, previews %t", values, settings, service, callers, previews)
			}
			continue
		}
		if settings["AVIARY_FOLDERS_ADDRESS"] != "aviary-supervisor."+release+".svc:50052" || at(service, "port") != 50052 || at(service, "targetPort") != "folders" ||
			at(named(at(supervisor, "ports"), "folders"), "containerPort") != 50052 {
			t.Errorf("%s: Substrate asks %s, which is %v", values, settings["AVIARY_FOLDERS_ADDRESS"], service)
		}
		// The caller's certificate is for the account of the pods that the policy lets in.
		account := at(find(objects, "Deployment", "ate-api-server", "ate-system"), "spec", "template", "spec", "serviceAccountName")
		if settings["AVIARY_FOLDERS_CLIENT"] != fmt.Sprintf("spiffe://cluster.local/ns/ate-system/sa/%v", account) || !slices.Equal(callers, []any{"ate-api-server"}) || !previews {
			t.Errorf("%s: %s and %v may ask for folders, and Substrate has them: %t", values, settings["AVIARY_FOLDERS_CLIENT"], callers, previews)
		}
	}
}

// Without database.external, the chart installs a PostgreSQL that Substrate
// and the Supervisors share, each with a user and a schema of its own.
// Otherwise it makes the Secrets of the connection strings from the values,
// or uses those that the values name.
func TestDatabase(t *testing.T) {
	objects := chart(t, "default")
	postgres := find(objects, "StatefulSet", "aviary-postgres")
	if postgres == nil {
		t.Fatal("the chart has no PostgreSQL")
	}
	setup := at(find(objects, "ConfigMap", "aviary-postgres-setup"), "data").(map[string]any)
	if !strings.Contains(setup["substrate-setup.sql"].(string), "agent_substrate.setup_schema") ||
		!strings.Contains(setup["aviary-setup.sql"].(string), `CREATE SCHEMA :"aviary_user"`) ||
		!strings.Contains(setup["setup.sh"].(string), "--file=/setup/aviary-setup.sql") {
		t.Errorf("setup of the database = %v", setup)
	}
	connections := map[string]any{
		"substrateOwner":     "postgresql://substrate_owner_user:substrate-owner@aviary-postgres.aviary-system.svc:5432/aviary?sslmode=disable",
		"substrateReadWrite": "postgresql://substrate_readwrite_user:substrate-readwrite@aviary-postgres.aviary-system.svc:5432/aviary?sslmode=disable",
	}
	if got := at(find(objects, "Secret", "aviary-database", "ate-system"), "stringData"); !reflect.DeepEqual(got, connections) {
		t.Errorf("Substrate's connection strings = %v, want %v", got, connections)
	}
	aviary := map[string]any{"aviary": "postgresql://aviary:aviary@aviary-postgres.aviary-system.svc:5432/aviary?sslmode=disable"}
	if got := at(find(objects, "Secret", "aviary-database", release), "stringData"); !reflect.DeepEqual(got, aviary) {
		t.Errorf("Aviary's connection string = %v, want %v", got, aviary)
	}
	api := variables(container(find(objects, "Deployment", "ate-api-server"), "ate-api-server"))
	if api["ATE_API_POSTGRES_OWNER_CONNECTION_STRING"] != "secret aviary-database substrateOwner" ||
		api["ATE_API_POSTGRES_READ_WRITE_CONNECTION_STRING"] != "secret aviary-database substrateReadWrite" {
		t.Errorf("API server env = %v", api)
	}
	// Only the Supervisors, the state metrics, the Job of the removal and
	// Substrate's API server reach the database.
	from := at(find(objects, "NetworkPolicy", "aviary-postgres"), "spec", "ingress", 0, "from")
	if !reflect.DeepEqual(at(from, 0, "podSelector", "matchExpressions", 1, "values"), []any{"supervisor", "state-metrics", "removal"}) ||
		at(from, 1, "namespaceSelector", "matchLabels", "kubernetes.io/metadata.name") != "ate-system" ||
		at(from, 1, "podSelector", "matchLabels", "app") != "ate-api-server" {
		t.Errorf("database reached from %v", from)
	}

	objects = chart(t, "external")
	for _, kind := range []string{"StatefulSet", "Secret"} {
		for _, name := range []string{"aviary-postgres", "aviary-database"} {
			if find(objects, kind, name) != nil {
				t.Errorf("the chart makes the %s %s although the values name a database", kind, name)
			}
		}
	}
	api = variables(container(find(objects, "Deployment", "ate-api-server"), "ate-api-server"))
	if api["ATE_API_POSTGRES_OWNER_CONNECTION_STRING"] != "secret database substrateOwner" {
		t.Errorf("API server env = %v", api)
	}
}

// Without events.external, the chart installs a Valkey that only the
// Supervisors reach.
func TestEvents(t *testing.T) {
	objects := chart(t, "default")
	if uri := at(find(objects, "Secret", "aviary-events"), "stringData", "uri"); uri != "valkey://default:aviary-valkey@aviary-valkey.aviary-system.svc:6379" {
		t.Errorf("event log = %v", uri)
	}
	deployment := find(objects, "Deployment", "aviary-valkey")
	if at(deployment, "spec", "replicas") != 1 || at(deployment, "spec", "strategy", "type") != "Recreate" {
		t.Error("a rollout could expose independent event logs to the Supervisors")
	}
	if at(container(deployment, "valkey"), "resources", "requests", "memory") != "256Mi" {
		t.Error("expected a memory request for the event log")
	}
	if !slices.Contains(args(container(deployment, "valkey")), "aviary-valkey") {
		t.Error("the chart's Valkey takes no password")
	}
	from := at(find(objects, "NetworkPolicy", "aviary-valkey"), "spec", "ingress", 0, "from")
	if count(from) != 1 || at(from, 0, "podSelector", "matchLabels", "app.kubernetes.io/component") != "supervisor" {
		t.Errorf("event log reached from %v", from)
	}
	objects = chart(t, "external")
	if find(objects, "Deployment", "aviary-valkey") != nil || find(objects, "Secret", "aviary-events") != nil {
		t.Error("the chart makes an event log although the values name one")
	}
	objects = chart(t, "set")
	if find(objects, "Deployment", "aviary-valkey") != nil ||
		at(find(objects, "Secret", "aviary-events"), "stringData", "uri") != "valkeys://shared.example.com:6379" {
		t.Error("the replicated installation did not use the external event log URL")
	}
}

// count returns the length of a list, or -1 if value is not a list.
func count(value any) int {
	list, ok := value.([]any)
	if !ok {
		return -1
	}
	return len(list)
}

// Without an object storage location, the chart's store keeps the snapshots
// in a volume, one that it makes or that the values name. Only Substrate and
// the Supervisors reach it.
func TestStore(t *testing.T) {
	for _, test := range []struct {
		values, claim  string
		made, together bool
	}{
		{values: "default", claim: "aviary-store", made: true, together: true},
		{values: "claim", claim: "objects"},
	} {
		objects := chart(t, test.values)
		store := find(objects, "Deployment", "aviary-store")
		if settings := variables(container(store, "versitygw")); settings["VGW_FSYNC"] != "true" {
			t.Errorf("%s: the store says that it has what the disk may not have: %v", test.values, settings)
		}
		pod := at(store, "spec", "template", "spec")
		if at(named(at(pod, "volumes"), "store"), "persistentVolumeClaim", "claimName") != test.claim {
			t.Errorf("%s: store volumes = %v, want the claim %s", test.values, at(pod, "volumes"), test.claim)
		}
		claim := find(objects, "PersistentVolumeClaim", "aviary-store")
		if (claim != nil) != test.made || (test.made && at(claim, "metadata", "annotations", "helm.sh/resource-policy") != "keep") {
			t.Errorf("%s: store claim = %v", test.values, claim)
		}
		if (at(pod, "affinity", "podAffinity") != nil) != test.together {
			t.Errorf("%s: store affinity = %v", test.values, at(pod, "affinity"))
		}
		if find(objects, "Secret", "aviary-store", "ate-system") == nil || find(objects, "Secret", "aviary-store", release) == nil {
			t.Errorf("%s: the store's key is not in both the release's namespace and ate-system", test.values)
		}
		from := at(find(objects, "NetworkPolicy", "aviary-store"), "spec", "ingress", 0, "from")
		if count(from) != 1 || !reflect.DeepEqual(at(from, 0, "podSelector", "matchExpressions", 0, "values"), []any{"ate-api-server", "atelet"}) {
			t.Errorf("%s: store reached from %v, want the API server and atelet", test.values, from)
		}
	}
	for _, values := range []string{"set", "external"} {
		if find(chart(t, values), "Deployment", "aviary-store") != nil {
			t.Errorf("%s: the chart has a store although the values name a location", values)
		}
	}
}

// The Supervisors keep the files of messages in the snapshots' object
// storage, under aviary/, or in one of their own, with its own key.
func TestFiles(t *testing.T) {
	key := func(secret string) map[string]string {
		return map[string]string{
			"AWS_ACCESS_KEY_ID":     "secret " + secret + " accessKeyId",
			"AWS_SECRET_ACCESS_KEY": "secret " + secret + " secretAccessKey",
		}
	}
	for _, test := range []struct {
		values, location, region, endpoint, pathStyle, secret string
		// store reports whether the Supervisors reach the chart's store.
		store bool
	}{
		{"default", "s3://aviary/aviary/", "us-east-1", "http://aviary-store.aviary-system.svc:7070", "true", "aviary-store", true},
		{"set", "s3://bucket/aviary/aviary/", "eu-west-1", "http://s3.example.com:9000", "true", "substrate-object-storage", false},
		{"external", "s3://bucket/aviary/", "us-east-1", "", "false", "object-storage", false},
		{"files", "s3://files/", "ap-northeast-2", "", "false", "aviary-files", false},
	} {
		objects := chart(t, test.values)
		env := variables(container(find(objects, "Deployment", "aviary-supervisor"), "supervisor"))
		want := key(test.secret)
		want["AVIARY_FILES_LOCATION"], want["AWS_REGION"], want["AWS_S3_USE_PATH_STYLE"] = test.location, test.region, test.pathStyle
		if test.endpoint != "" {
			want["AWS_ENDPOINT_URL"] = test.endpoint
		}
		for name, value := range want {
			if env[name] != value {
				t.Errorf("%s: %s = %q, want %q", test.values, name, env[name], value)
			}
		}
		if _, set := env["AWS_ENDPOINT_URL"]; set && test.endpoint == "" {
			t.Errorf("%s: AWS_ENDPOINT_URL = %q, want none", test.values, env["AWS_ENDPOINT_URL"])
		}
		if store := find(objects, "NetworkPolicy", "aviary-store"); store != nil {
			from := at(store, "spec", "ingress", 1, "from")
			reached := count(from) == 1 && at(from, 0, "podSelector", "matchLabels", "app.kubernetes.io/component") == "supervisor"
			if reached != test.store || (!test.store && count(at(store, "spec", "ingress")) != 1) {
				t.Errorf("%s: the store's ingress = %v, want the Supervisors in it: %v", test.values, at(store, "spec", "ingress"), test.store)
			}
		}
	}
	// The keys that the chart makes are where the Supervisors read them.
	set := chart(t, "set")
	if find(set, "Secret", "substrate-object-storage", release) == nil || find(set, "Secret", "substrate-object-storage", "ate-system") == nil {
		t.Error("set: the object storage's key is not in both the release's namespace and ate-system")
	}
	if secret := find(chart(t, "files"), "Secret", "aviary-files", release); at(secret, "stringData", "accessKeyId") != "AKIA1111" ||
		at(secret, "stringData", "secretAccessKey") != "another" {
		t.Errorf("files: the key of their storage = %v", secret)
	}
	account := find(set, "ServiceAccount", "aviary-supervisor")
	if at(account, "metadata", "annotations", "eks.amazonaws.com/role-arn") != "arn:aws:iam::012345678901:role/aviary-supervisor" {
		t.Errorf("set: the Supervisors' service account = %v, want the values' annotations", account)
	}
}

// A credential that the values change restarts the pods that read it when they start, and no
// others.
func TestChangedCredentials(t *testing.T) {
	for _, test := range []struct {
		values, changed string
		restarted       []string
	}{
		{"credentials", "database.external.aviary", []string{"aviary-state-metrics", "aviary-supervisor"}},
		{"credentials", "database.external.substrateOwner", []string{"ate-api-server"}},
		{"credentials", "database.external.substrateReadWrite", []string{"ate-api-server"}},
		{"credentials", "events.external.uri", []string{"aviary-supervisor"}},
		{"credentials", "objectStorage.secretAccessKey", []string{"ate-api-server", "atelet"}},
		{"credentials", "objectStorage.files.secretAccessKey", []string{"aviary-supervisor"}},
		// Without a location of their own, the files are in the snapshots' storage.
		{"set", "objectStorage.secretAccessKey", []string{"ate-api-server", "atelet", "aviary-supervisor"}},
	} {
		after := chart(t, test.values+"-"+test.changed)
		var restarted []string
		for _, object := range chart(t, test.values) {
			kind, name := object["kind"].(string), at(object, "metadata", "name").(string)
			if pod := at(object, "spec", "template"); pod != nil && kind != "Job" && !reflect.DeepEqual(pod, at(find(after, kind, name), "spec", "template")) {
				restarted = append(restarted, name)
			}
		}
		slices.Sort(restarted)
		if !slices.Equal(restarted, test.restarted) {
			t.Errorf("%s: a new %s restarts %v, want %v", test.values, test.changed, restarted, test.restarted)
		}
	}
}

// Sandboxes can take all the CPU of a node, which then leaves next to none to the pods that
// request none.
func TestEveryPodRequestsCPU(t *testing.T) {
	requests := func(container any) bool { return at(container, "resources", "requests", "cpu") != nil }
	for _, object := range chart(t, "default") {
		switch object["kind"] {
		case "Deployment", "StatefulSet", "DaemonSet":
			pod := at(object, "spec", "template", "spec")
			containers, _ := at(pod, "containers").([]any)
			first, _ := at(pod, "initContainers").([]any)
			if !slices.ContainsFunc(slices.Concat(containers, first), requests) {
				t.Errorf("%v %v requests no CPU", object["kind"], at(object, "metadata", "name"))
			}
		}
	}
}

// The chart installs Substrate for the release's Supervisors, with the
// installation's values.
func TestSubstrate(t *testing.T) {
	for _, test := range []struct {
		values, location, detach, storageSecret, gvisor string
		storage                                         map[string]string
		registryReplacement, credentialProvider         bool
	}{
		{values: "default", location: "s3://aviary/", detach: "30m",
			storageSecret: "aviary-store", gvisor: "gs://gvisor/",
			storage: map[string]string{"AWS_REGION": "us-east-1", "AWS_ENDPOINT_URL": "http://aviary-store.aviary-system.svc:7070", "AWS_S3_USE_PATH_STYLE": "true",
				"AWS_ACCESS_KEY_ID": "secret aviary-store accessKeyId", "AWS_SECRET_ACCESS_KEY": "secret aviary-store secretAccessKey"}},
		{values: "set", location: "s3://bucket/aviary/", detach: "2h",
			storageSecret: "substrate-object-storage", gvisor: "s3://bucket/gvisor/",
			storage: map[string]string{"AWS_REGION": "eu-west-1", "AWS_ENDPOINT_URL": "http://s3.example.com:9000", "AWS_S3_USE_PATH_STYLE": "true",
				"AWS_ACCESS_KEY_ID": "secret substrate-object-storage accessKeyId", "AWS_SECRET_ACCESS_KEY": "secret substrate-object-storage secretAccessKey"},
			registryReplacement: true, credentialProvider: true},
	} {
		objects := chart(t, test.values)
		if location := at(find(objects, "ConfigMap", "ate-api-server-envvars"), "data", "ATE_API_SNAPSHOT_LOCATION"); location != test.location {
			t.Errorf("%s: snapshot location = %v, want %s", test.values, location, test.location)
		}
		// atelet downloads the gVisor releases from the location in the
		// values, at their paths in gs://gvisor.
		releases := 0
		for _, version := range at(find(objects, "SandboxConfig", "gvisor-default"), "spec", "versions").([]any) {
			for arch, assets := range at(version, "assets").(map[string]any) {
				releases++
				if url := at(assets, "gvisor", "url").(string); !strings.HasPrefix(url, test.gvisor+"releases/release/") {
					t.Errorf("%s: gVisor release of %s for %s at %s, want one under %s", test.values, at(version, "name"), arch, url, test.gvisor)
				}
			}
		}
		if releases == 0 {
			t.Errorf("%s: SandboxConfig gvisor-default names no release of gVisor", test.values)
		}
		atelet := find(objects, "DaemonSet", "atelet")
		flags := args(container(atelet, "atelet"))
		for _, want := range []string{"--snapshot-upload-delay=1ms", "--snapshot-detach-delay=" + test.detach} {
			if !slices.Contains(flags, want) {
				t.Errorf("%s: atelet args = %v, want %s", test.values, flags, want)
			}
		}
		replaced := slices.Contains(flags, "--localhost-registry-replacement=registry.example.com:5000")
		provided := slices.Contains(flags, "--image-credential-provider-bin-dir=/run/image-credential-provider/bin")
		volume := named(at(atelet, "spec", "template", "spec", "volumes"), "image-credential-provider-config")
		if replaced != test.registryReplacement || provided != test.credentialProvider || (volume != nil) != test.credentialProvider {
			t.Errorf("%s: atelet args = %v, credential provider volume %v", test.values, flags, volume)
		}

		api := find(objects, "Deployment", "ate-api-server")
		for _, workload := range []map[string]any{api, atelet} {
			storage := variables(container(workload, "objectstore-plugin"))
			if storage["ATE_STORAGE_BACKEND"] != "s3" {
				t.Errorf("%s: %v stores snapshots in %q, want s3", test.values, at(workload, "metadata", "name"), storage["ATE_STORAGE_BACKEND"])
			}
			for name, want := range test.storage {
				if storage[name] != want {
					t.Errorf("%s: %v object storage %s = %q, want %q", test.values, at(workload, "metadata", "name"), name, storage[name], want)
				}
			}
		}
		if owners := args(container(api, "ate-api-server")); !slices.Contains(owners,
			"--authz-bootstrap-owners=system:serviceaccount:ate-system:ate-client,system:serviceaccount:aviary-system:aviary-supervisor") {
			t.Errorf("%s: API server args = %v, want the Supervisors as owners", test.values, owners)
		}
		egress := args(container(find(objects, "Deployment", "atenet-egress"), "ext-proc"))
		for _, want := range []string{"--credential-provider-name=aviary-project.dev",
			"--credential-provider-address=aviary-supervisor.aviary-system.svc:50051",
			"--credential-provider-server-name=aviary-supervisor.aviary-system.svc"} {
			if !slices.Contains(egress, want) {
				t.Errorf("%s: egress gateway args = %v, want %s", test.values, egress, want)
			}
		}
		router := args(container(find(objects, "Deployment", "atenet-router"), "atenet-router"))
		if !slices.Contains(router, "--ingress-allowed-spiffe-ids=spiffe://cluster.local/ns/ate-system/sa/atenet-client,spiffe://cluster.local/ns/aviary-system/sa/aviary-supervisor") {
			t.Errorf("%s: router args = %v, want the Supervisors let in", test.values, router)
		}
		// Of the release's namespace, only the Supervisors reach Substrate's
		// API.
		access := at(find(objects, "NetworkPolicy", "aviary-supervisor", "ate-system"), "spec")
		if at(access, "podSelector", "matchLabels", "app") != "ate-api-server" ||
			at(access, "ingress", 0, "from", 0, "namespaceSelector", "matchLabels", "kubernetes.io/metadata.name") != "aviary-system" ||
			at(access, "ingress", 0, "from", 0, "podSelector", "matchLabels", "app.kubernetes.io/component") != "supervisor" {
			t.Errorf("%s: access to Substrate's API = %v", test.values, access)
		}
	}

	objects := chart(t, "set")
	// Sandboxes that sleep trust the authority that the chart made in it.
	if at(find(objects, "Namespace", "ate-system"), "metadata", "annotations", "helm.sh/resource-policy") != "keep" {
		t.Error("uninstalling the chart deletes the keys that it made for Substrate")
	}
	secret := find(objects, "Secret", "substrate-object-storage", "ate-system")
	if !reflect.DeepEqual(at(secret, "stringData"), map[string]any{"accessKeyId": "AKIA0000", "secretAccessKey": "a-secret"}) {
		t.Errorf("object storage Secret = %v", secret)
	}
	authentication := at(find(objects, "ConfigMap", "ate-api-authentication"), "data", "authentication.yaml").(string)
	if !strings.Contains(authentication, "issuer: https://oidc.example.com/id/0123") || strings.Contains(authentication, "discoveryTokenFile:") {
		t.Errorf("authentication = %s, want the issuer of the values, discovered publicly", authentication)
	}
	for _, name := range []string{"ate-api-server", "atelet"} {
		account := find(objects, "ServiceAccount", name)
		if at(account, "metadata", "annotations", "eks.amazonaws.com/role-arn") != "arn:aws:iam::111111111111:role/substrate" {
			t.Errorf("service account %s = %v, want the annotations of the values", name, at(account, "metadata"))
		}
	}
	if at(find(objects, "ConfigMap", "ate-otel-config"), "data", "OTEL_EXPORTER_OTLP_ENDPOINT") != "http://collector.example.com:4317" {
		t.Errorf("telemetry = %v", find(objects, "ConfigMap", "ate-otel-config"))
	}
	if find(chart(t, "external"), "Secret", "substrate-object-storage") != nil {
		t.Error("the chart makes the object storage's Secret although the values name one")
	}
}

// The chart defines the resources that declare spaces and what is in them. The
// definitions outlive the release, and rule the names of all but the Members, which
// say whom they declare. The Supervisors may read
// the resources of every namespace, hold the Spaces and the Agents until what they
// declare is deleted, and report the status of each, and nothing else in the cluster. The
// Secrets of a namespace are theirs to read only once the role for that is bound
// there.
func TestSpaces(t *testing.T) {
	objects := chart(t, "default")
	declaring := []any{"spaces", "members", "secretstores", "modelproviders", "mcpservers", "sandboxes", "agents"}
	var statuses []any
	for _, resource := range declaring {
		definition := find(objects, "CustomResourceDefinition", fmt.Sprint(resource, ".aviary-project.dev"))
		names := at(definition, "spec", "versions", 0, "schema", "openAPIV3Schema", "x-kubernetes-validations", 0, "rule")
		if at(definition, "metadata", "annotations", "helm.sh/resource-policy") != "keep" || at(definition, "spec", "scope") != "Namespaced" ||
			(names == nil) != (resource == "members") {
			t.Errorf("the definition of %s = %v, want a namespaced one that the release keeps, with a rule for its name", resource, definition)
		}
		// Whoever waits for a new resource waits until a Supervisor has seen it.
		if seen := at(definition, "spec", "versions", 0, "schema", "openAPIV3Schema", "properties", "status", "default", "observedGeneration"); fmt.Sprint(seen) != "-1" {
			t.Errorf("a new resource of %s has the observed generation %v, want -1", resource, seen)
		}
		statuses = append(statuses, fmt.Sprint(resource, "/status"))
	}
	for name, want := range map[string][]any{
		"aviary-supervisor": {
			map[string]any{"apiGroups": []any{"aviary-project.dev"}, "resources": declaring, "verbs": []any{"get", "list", "watch"}},
			map[string]any{"apiGroups": []any{"aviary-project.dev"}, "resources": []any{"spaces", "agents"}, "verbs": []any{"patch"}},
			map[string]any{"apiGroups": []any{"aviary-project.dev"}, "resources": statuses, "verbs": []any{"patch"}},
		},
		"aviary-secrets": {map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "verbs": []any{"get"}}},
	} {
		if role := find(objects, "ClusterRole", name); !reflect.DeepEqual(at(role, "rules"), want) {
			t.Errorf("the rules of %s = %v, want %v", name, at(role, "rules"), want)
		}
	}
	var roles []string
	for _, object := range objects {
		if at(object, "subjects", 0, "name") == "aviary-supervisor" {
			roles = append(roles, fmt.Sprint(at(object, "kind"), " to ", at(object, "roleRef", "kind"), " ", at(object, "roleRef", "name")))
		}
	}
	if want := []string{"ClusterRoleBinding to ClusterRole aviary-supervisor"}; !slices.Equal(roles, want) {
		t.Errorf("the roles of the Supervisors = %v, want %v", roles, want)
	}
	supervisor := find(objects, "Deployment", "aviary-supervisor", "aviary-system")
	if at(supervisor, "spec", "template", "spec", "automountServiceAccountToken") != true {
		t.Error("the Supervisors have no token for the cluster's API")
	}
}
