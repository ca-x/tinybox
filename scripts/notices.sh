#!/bin/sh
# Keep the same notices in the embedded Web assets of the Docker and LPK builds.
set -eu
cd "$(dirname "$0")/.."
linux=$(go list -m -f '{{.Dir}}' github.com/goccy/go-linux)
kernel=$(go list -m -f '{{.Dir}}' github.com/goccy/linuxwasm2go)
{
  cat THIRD-PARTY.md
  cat "$linux/LICENSE" "$kernel/THIRD-PARTY.md" "$kernel/COPYING"
  cat "$linux/licenses/go/LICENSE" "$linux/licenses/zig/LICENSE" "$linux/licenses/musl/COPYRIGHT"
  go list -m -f '{{if not .Main}}{{.Path}} {{.Dir}}{{end}}' all | while read -r name dir; do
    [ -n "$dir" ] || continue
    for file in LICENSE LICENSE.md LICENSE.txt COPYING NOTICE; do
      if [ -f "$dir/$file" ]; then
        printf '\n\n## %s (%s)\n\n' "$name" "$file"
        cat "$dir/$file"
      fi
    done
  done
} >web/dist/third-party.md
