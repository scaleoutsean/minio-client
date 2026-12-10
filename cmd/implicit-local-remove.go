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
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// explicitLocalPath reports whether the user marked urlStr as a filesystem
// path. Callers must pass the raw argument: filepath.Clean strips the "./"
// prefix that this check depends on.
func explicitLocalPath(urlStr string) bool {
	if filepath.IsAbs(urlStr) {
		return true
	}
	slash := filepath.ToSlash(urlStr)
	return strings.HasPrefix(slash, "./") || strings.HasPrefix(slash, "../")
}

func pathHasSeparator(urlStr string) bool {
	return strings.Contains(filepath.ToSlash(urlStr), "/")
}

// isImplicitLocalRemove reports that rm/rb would fall back to the local
// filesystem for a path whose first segment is shaped like an alias but did
// not resolve to one.
//
// resolvedAlias is the alias returned by expandAlias. An empty alias means
// the filesystem fallback. Explicit local paths (absolute, "./", "../") are
// left alone. A bare file such as `mc rm README` is left alone. A bare
// directory is refused: `mc rm -r --force <name>` is classified as site-wide
// removal, and `--dangerous` would then delete that local directory. rb sets
// refuseBare for every bare name, because rb treats it as site-wide removal
// even when the path is not a directory yet.
//
// cp and mirror keep the filesystem fallback. This guard is only for remove.
func isImplicitLocalRemove(resolvedAlias, urlStr string, refuseBare bool) bool {
	if resolvedAlias != "" || urlStr == "" || explicitLocalPath(urlStr) {
		return false
	}
	if urlRgx.MatchString(urlStr) {
		return false
	}
	alias, _ := url2Alias(urlStr)
	if !isValidAlias(alias) {
		return false
	}
	if !refuseBare && !pathHasSeparator(urlStr) {
		return false
	}
	return true
}

// bareAliasDir reports whether urlStr is a relative alias-shaped name of an
// existing directory. Those names are the `mc rm -r --force --dangerous`
// form of the same local-delete footgun.
func bareAliasDir(urlStr string) bool {
	if urlStr == "" || pathHasSeparator(urlStr) || explicitLocalPath(urlStr) {
		return false
	}
	alias, _ := url2Alias(urlStr)
	if !isValidAlias(alias) {
		return false
	}
	info, err := os.Stat(urlStr)
	return err == nil && info.IsDir()
}

func implicitLocalRemoveTarget(resolvedAlias, urlStr string, refuseBare bool) bool {
	if !refuseBare && bareAliasDir(urlStr) {
		refuseBare = true
	}
	return isImplicitLocalRemove(resolvedAlias, urlStr, refuseBare)
}

func implicitLocalRemoveMessage(urlStr string) string {
	head, _ := url2Alias(urlStr)
	shown := filepath.ToSlash(urlStr)
	// A bare directory is still classified as site-wide removal after
	// filepath.Clean drops the "./" prefix, so the explicit form needs
	// --dangerous as well. A path with a separator does not.
	if !pathHasSeparator(urlStr) {
		return fmt.Sprintf("Alias `%s` is not configured, so this would delete a local path. To delete the local directory, use `./%s` with `--force` and `--dangerous`.", head, shown)
	}
	return fmt.Sprintf("Alias `%s` is not configured, so this would delete a local path. To delete the local path, use `./%s`.", head, shown)
}

func refuseImplicitLocalRemove(resolvedAlias, urlStr string, refuseBare bool) {
	if !implicitLocalRemoveTarget(resolvedAlias, urlStr, refuseBare) {
		return
	}
	fatalIf(errImplicitLocalRemove(urlStr), "Refusing to remove `%s`.", urlStr)
}
