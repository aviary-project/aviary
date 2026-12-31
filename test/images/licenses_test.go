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

// The licenses and notices of a package are copied, wherever in it they are. A package has to
// come with a license that is allowed, and with none that is not, unless the repository has
// its license. The build also fails if there are no packages, which means that they could
// not be listed.
func TestGatheringLicenses(t *testing.T) {
	const allowed, refused = "Permission is hereby granted, free of charge, to any\nperson obtaining a copy", "GNU GENERAL PUBLIC LICENSE\nVersion 2"
	from := t.TempDir()
	for file, text := range map[string]string{
		"whole/LICENSE": allowed, "whole/inner/NOTICE.txt": "", "whole/license.go": "", "whole/main.go": "",
		"either/COPYING": "Take the one that you like.", "either/LICENSE-MIT": allowed,
		"bare/main.go": "", "nested/inner/LICENSE": allowed,
		"other/LICENSE": "All rights reserved.", "other/NOTICE": "It has a part of which is said: " + allowed,
		"mixed/LICENSE": allowed, "mixed/inner/COPYING": refused,
		"later/LICENSE": "Business Source License 1.1\nChange License: Apache License, Version 2.0",
	} {
		path := filepath.Join(from, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		packages      []string
		want, failure string
	}{
		{packages: []string{"example.com/whole whole", "either either"}, want: "either/COPYING either/LICENSE-MIT example.com/whole/LICENSE example.com/whole/inner/NOTICE.txt"},
		{packages: []string{"zlib bare", "musl"}, want: "musl/COPYRIGHT zlib/LICENSE"},
		{packages: []string{"zlib mixed"}, want: "zlib/LICENSE zlib/inner/COPYING"},
		{packages: []string{"either either", "unheard-of bare"}, failure: "unheard-of comes without its license"},
		{packages: []string{"unheard-of nested"}, failure: "unheard-of comes without its license"},
		{packages: []string{"unheard-of other"}, failure: "unheard-of has a license that is not allowed"},
		{packages: []string{"unheard-of mixed"}, failure: "unheard-of has a license that is not allowed"},
		{packages: []string{"unheard-of later"}, failure: "unheard-of has a license that is not allowed"},
		{failure: "no packages"},
	} {
		var lines strings.Builder
		for _, each := range test.packages {
			name, dir, found := strings.Cut(each, " ")
			if found {
				name += " " + filepath.Join(from, dir)
			}
			lines.WriteString(name + "\n")
		}
		to := t.TempDir()
		gather := exec.Command("sh", "../../images/licenses/gather.sh", to)
		gather.Stdin = strings.NewReader(lines.String())
		said, err := gather.CombinedOutput()
		if test.failure != "" {
			if err == nil || !strings.Contains(string(said), test.failure) {
				t.Errorf("gathering for %q said %q, %v, want it to fail with %q", test.packages, said, err, test.failure)
			}
			continue
		}
		if err != nil {
			t.Errorf("gathering for %q: %v: %s", test.packages, err, said)
		}
		var got []string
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
