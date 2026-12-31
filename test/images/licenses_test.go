// Package images tests the scripts with which the images are built.
package images

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The licenses and notices of a package are copied, wherever in it they are, and those of a
// package that comes without them are the repository's. If it has none either, or if there
// are no packages, which means that they could not be listed, the build fails.
func TestGatheringLicenses(t *testing.T) {
	from := t.TempDir()
	for _, file := range []string{"whole/LICENSE", "whole/inner/NOTICE.txt", "whole/license.go", "whole/main.go", "nested/inner/LICENSE", "bare/main.go"} {
		path := filepath.Join(from, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(file), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		packages, want, failure string
	}{
		{packages: "example.com/whole " + from + "/whole\n", want: "example.com/whole/LICENSE example.com/whole/inner/NOTICE.txt"},
		{packages: "zlib " + from + "/bare\nmusl\n", want: "musl/COPYRIGHT zlib/LICENSE"},
		{packages: "zlib " + from + "/nested\n", want: "zlib/LICENSE zlib/inner/LICENSE"},
		{packages: "unheard-of " + from + "/bare\n", failure: "unheard-of"},
		{packages: "unheard-of " + from + "/nested\n", failure: "unheard-of"},
		{packages: "", failure: "no packages"},
	} {
		to := t.TempDir()
		gather := exec.Command("sh", "../../images/licenses/gather.sh", to)
		gather.Stdin = strings.NewReader(test.packages)
		said, err := gather.CombinedOutput()
		if test.failure != "" {
			if err == nil || !strings.Contains(string(said), test.failure) {
				t.Errorf("gathering for %q said %q, %v, want it to fail and name %q", test.packages, said, err, test.failure)
			}
			continue
		}
		var got []string
		if err != nil {
			t.Errorf("gathering for %q: %v: %s", test.packages, err, said)
		}
		if err := filepath.WalkDir(to, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				got = append(got, strings.TrimPrefix(path, to+"/"))
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if strings.Join(got, " ") != test.want {
			t.Errorf("gathering for %q copied %q, want %q", test.packages, got, test.want)
		}
	}
}
