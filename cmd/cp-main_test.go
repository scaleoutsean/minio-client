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
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/minio/cli"
	"github.com/scaleoutsean/minio-client/pkg/probe"
)

func TestMaxWorkersEnvironment(t *testing.T) {
	for _, command := range []cli.Command{cpCmd, mirrorCmd} {
		t.Run(command.Name, func(t *testing.T) {
			for _, tc := range []struct {
				name    string
				env     string
				unset   bool
				args    []string
				want    int
				wantErr bool
			}{
				{name: "unset", unset: true},
				{name: "automatic", env: "0"},
				{name: "environment", env: "2", want: 2},
				{name: "flag overrides environment", env: "2", args: []string{"--max-workers", "4"}, want: 4},
				{name: "flag restores automatic", env: "2", args: []string{"--max-workers", "0"}},
				{name: "invalid environment", env: "invalid", wantErr: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Setenv("MC_MAX_WORKERS", tc.env)
					if tc.unset {
						if err := os.Unsetenv("MC_MAX_WORKERS"); err != nil {
							t.Fatal(err)
						}
					}

					got := -1
					app := cli.NewApp()
					app.Commands = []cli.Command{{
						Name:  command.Name,
						Flags: command.Flags,
						Action: func(ctx *cli.Context) error {
							got = ctx.Int("max-workers")
							return nil
						},
					}}
					args := append([]string{"mc", command.Name}, tc.args...)
					err := app.Run(args)
					if (err != nil) != tc.wantErr {
						t.Fatalf("Run() error = %v, want error %t", err, tc.wantErr)
					}
					if !tc.wantErr && got != tc.want {
						t.Fatalf("max-workers = %d, want %d", got, tc.want)
					}
				})
			}
		})
	}
}

type testCopyProgress struct{}

func (testCopyProgress) Read(p []byte) (int, error) { return len(p), nil }
func (testCopyProgress) Get() int64                 { return 0 }
func (testCopyProgress) SetTotal(int64)             {}

func setupCopyTestConfig(t *testing.T) {
	t.Helper()
	previous := loadMcConfig
	loadMcConfig = func() (*configV10, *probe.Error) { return newMcConfig(), nil }
	t.Cleanup(func() { loadMcConfig = previous })
}

func TestCopyIgnoreExisting(t *testing.T) {
	setupCopyTestConfig(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	if err := os.WriteFile(source, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		target    string
		existing  string
		want      string
		wantError bool
	}{
		{name: "missing", target: "missing", want: "new"},
		{name: "existing", target: "existing", existing: "old", want: "old"},
		{name: "stat error", target: "not-a-directory/child", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(dir, tc.target)
			if tc.existing != "" {
				if err := os.WriteFile(target, []byte(tc.existing), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.wantError {
				if err := os.WriteFile(filepath.Join(dir, "not-a-directory"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			result := doCopy(context.Background(), doCopyOpts{
				cpURLs: URLs{
					SourceContent: &ClientContent{URL: *newClientURL(source), Size: 3},
					TargetContent: &ClientContent{URL: *newClientURL(target)},
				},
				pg:          testCopyProgress{},
				ifNotExists: true,
			})
			if (result.Error != nil) != tc.wantError {
				t.Fatalf("unexpected copy error: %v", result.Error)
			}
			if !tc.wantError {
				data, err := os.ReadFile(target)
				if err != nil || string(data) != tc.want {
					t.Fatalf("target = %q, err = %v; want %q", data, err, tc.want)
				}
			}
		})
	}
}

func TestCopyIgnoreExistingS3(t *testing.T) {
	setupCopyTestConfig(t)
	const size = 17 * 1024 * 1024
	source := filepath.Join(t.TempDir(), "source")
	file, err := os.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		headStatus int
		putStatus  int
		wantPuts   int
		wantError  bool
	}{
		{name: "existing", headStatus: http.StatusOK},
		{name: "created", headStatus: http.StatusNotFound, putStatus: http.StatusOK, wantPuts: 1},
		{name: "concurrent creation", headStatus: http.StatusNotFound, putStatus: http.StatusPreconditionFailed, wantPuts: 1},
		{name: "denied", headStatus: http.StatusForbidden, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var puts int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Query().Has("location"):
					fmt.Fprint(w, `<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">us-east-1</LocationConstraint>`)
				case r.Method == http.MethodHead:
					if tc.headStatus == http.StatusOK {
						w.Header().Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
						w.Header().Set("ETag", `"existing"`)
					}
					w.WriteHeader(tc.headStatus)
				case r.Method == http.MethodPut:
					puts++
					if r.Header.Get("If-None-Match") != "*" {
						t.Errorf("missing conditional write header: %v", r.Header)
					}
					if _, err := io.Copy(io.Discard, r.Body); err != nil {
						t.Error(err)
					}
					w.WriteHeader(tc.putStatus)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			t.Setenv("MC_HOST_cptest", strings.Replace(server.URL, "http://", "http://access:secret@", 1))

			result := doCopy(context.Background(), doCopyOpts{
				cpURLs: URLs{
					SourceContent: &ClientContent{URL: *newClientURL(source), Size: size},
					TargetAlias:   "cptest",
					TargetContent: &ClientContent{URL: *newClientURL(server.URL + "/bucket/key")},
				},
				pg:          testCopyProgress{},
				ifNotExists: true,
			})
			if (result.Error != nil) != tc.wantError {
				t.Fatalf("unexpected copy error: %v", result.Error)
			}
			if puts != tc.wantPuts {
				t.Fatalf("got %d PUT requests, want %d", puts, tc.wantPuts)
			}
		})
	}
}

func TestFilePutIfNotExists(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	client, err := fsNew(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"first", "second"} {
		_, err = client.Put(context.Background(), strings.NewReader(data), int64(len(data)), nil, PutOptions{ifNotExists: true})
		if data == "first" && err != nil {
			t.Fatal(err)
		}
		if data == "second" {
			if err == nil {
				t.Fatal("expected an existing target error")
			}
			if _, ok := err.ToGoError().(ObjectAlreadyExists); !ok {
				t.Fatalf("unexpected error: %v", err)
			}
		}
	}
	data, e := os.ReadFile(target)
	if e != nil || string(data) != "first" {
		t.Fatalf("target = %q, err = %v", data, e)
	}
}

func TestParseMetaData(t *testing.T) {
	metaDataCases := []struct {
		input  string
		output map[string]string
		err    error
		status bool
	}{
		// success scenario using ; as delimiter
		{"key1=value1;key2=value2", map[string]string{"Key1": "value1", "Key2": "value2"}, nil, true},
		// success scenario using ; as delimiter
		{"key1=m1=m2,m3=m4;key2=value2", map[string]string{"Key1": "m1=m2,m3=m4", "Key2": "value2"}, nil, true},
		// success scenario using = more than once
		{"Cache-Control=max-age=90000,min-fresh=9000;key1=value1;key2=value2", map[string]string{"Cache-Control": "max-age=90000,min-fresh=9000", "Key1": "value1", "Key2": "value2"}, nil, true},
		// using different delimiter, other than '=' between key value
		{"key1:value1;key2:value2", nil, ErrInvalidMetadata, false},
		// using no delimiter
		{"key1:value1:key2:value2", nil, ErrInvalidMetadata, false},
		// success: use value in quotes
		{"Content-Disposition='form-data; name=\"description\"'", map[string]string{"Content-Disposition": "form-data; name=\"description\""}, nil, true},
		// success: use value in double quotes
		{"Content-Disposition=\"form-data; name='description'\"", map[string]string{"Content-Disposition": "form-data; name='description'"}, nil, true},
		// fail: unterminated quote
		{"Content-Disposition='form-data; name=\"description\"", nil, ErrInvalidMetadata, false},
		// fail: unterminated double quote
		{"Content-Disposition=\"form-data; name='description'", nil, ErrInvalidMetadata, false},
		// success: use value and key in quotes
		{"\"Content-Disposition\"='form-data; name=\"description\"'", map[string]string{"Content-Disposition": "form-data; name=\"description\""}, nil, true},
		// success: use value and key in quotes
		{"\"Content=Disposition;Other key part=this is also key data\"='form-data; name=\"description\"'", map[string]string{"Content=Disposition;Other key part=this is also key data": "form-data; name=\"description\""}, nil, true},
	}

	for idx, testCase := range metaDataCases {
		metaDatamap, errMeta := getMetaDataEntry(testCase.input)
		if testCase.status == true {
			if errMeta != nil {
				t.Fatalf("Test %d: generated error not matching, expected = `%s`, found = `%s`", idx+1, testCase.err, errMeta)
			}
			if !reflect.DeepEqual(metaDatamap, testCase.output) {
				t.Fatalf("Test %d: generated Map not matching, expected = `%s`, found = `%s`", idx+1, testCase.input, metaDatamap)
			}
		}

		if testCase.status == false {
			if !reflect.DeepEqual(metaDatamap, testCase.output) {
				t.Fatalf("Test %d: generated Map not matching, expected = `%s`, found = `%s`", idx+1, testCase.input, metaDatamap)
			}
			if errMeta.Cause.Error() != testCase.err.Error() {
				t.Fatalf("Test %d: generated error not matching, expected = `%s`, found = `%s`", idx+1, testCase.err, errMeta)
			}
		}
	}
}
