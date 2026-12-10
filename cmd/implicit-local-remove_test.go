// Copyright (c) 2015-2022 MinIO, Inc.
//
// This file is part of MinIO Object Storage stack
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsImplicitLocalRemove(t *testing.T) {
	abs := filepath.Join(string(filepath.Separator), "tmp", "pepsi-intern", "foo")
	cases := []struct {
		name       string
		alias      string
		url        string
		refuseBare bool
		want       bool
	}{
		{"unknown alias with children", "", "pepsi-intern/s3-policy-tester/drafts", false, true},
		{"shell glob left literal", "", "pepsi-intern/*", false, true},
		{"trailing slash", "", "pepsi-intern/", false, true},
		{"relative dir that looks like an alias", "", "notes/out.md", false, true},
		{"explicit dot slash", "", "./pepsi-intern/*", false, false},
		{"explicit parent", "", "../pepsi-intern/foo", false, false},
		{"absolute", "", abs, false, false},
		{"bare file kept for rm", "", "README", false, false},
		{"bare makefile kept for rm", "", "Makefile", false, false},
		{"bare dir refused for rb", "", "pepsi-intern", true, true},
		{"help example starts with a digit", "", "1999/old-backup.tgz", false, false},
		{"dot in the first segment", "", "file.txt/nope", false, false},
		{"bare dotted name", "", "file.txt", false, false},
		{"configured alias", "pepsi", "pepsi/bucket/obj", false, false},
		{"https url", "", "https://example.com/bucket/obj", false, false},
		{"empty", "", "", false, false},
		{"clean would hide the dot slash", "", "./pepsi-intern/foo", false, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := isImplicitLocalRemove(tt.alias, tt.url, tt.refuseBare)
			if got != tt.want {
				t.Fatalf("isImplicitLocalRemove(%q, %q, %v) = %v, want %v", tt.alias, tt.url, tt.refuseBare, got, tt.want)
			}
		})
	}
}

func TestBareAliasDir(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("pepsi-intern", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("README", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !implicitLocalRemoveTarget("", "pepsi-intern", false) {
		t.Fatal("bare directory named like an alias should be refused for rm")
	}
	if implicitLocalRemoveTarget("", "README", false) {
		t.Fatal("bare file should stay removable")
	}
	if implicitLocalRemoveTarget("", "./pepsi-intern", false) {
		t.Fatal("explicit local directory should stay removable")
	}
	if !implicitLocalRemoveTarget("", "pepsi-intern", true) {
		t.Fatal("rb refuses the bare directory")
	}
}

func TestImplicitLocalRemoveMessage(t *testing.T) {
	got := implicitLocalRemoveMessage("pepsi-intern/*")
	want := "Alias `pepsi-intern` is not configured, so this would delete a local path. To delete the local path, use `./pepsi-intern/*`."
	if got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
	err := errImplicitLocalRemove("pepsi-intern/*")
	if err == nil || err.ToGoError().Error() != want {
		t.Fatalf("probe error = %v, want %q", err, want)
	}

	got = implicitLocalRemoveMessage("pepsi-intern")
	want = "Alias `pepsi-intern` is not configured, so this would delete a local path. To delete the local directory, use `./pepsi-intern` with `--force` and `--dangerous`."
	if got != want {
		t.Fatalf("bare message = %q, want %q", got, want)
	}
}
