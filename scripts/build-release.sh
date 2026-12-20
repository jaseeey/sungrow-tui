#!/usr/bin/env bash
# Builds the downloads of a release into dist. The tag must be checked out with nothing changed, as Go takes the
# version from it. 'sungrowctl update' in older versions needs the names of the files to stay the same.
set -euo pipefail

tag=${1:?usage: build-release.sh <tag>}
cd "$(dirname "$0")/.."
rm -rf dist
mkdir dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export CGO_ENABLED=0 GOARM=6 # which every Raspberry Pi can run

for target in linux/amd64 linux/arm64 linux/arm darwin/amd64 darwin/arm64; do
    export GOOS=${target%/*} GOARCH=${target#*/}
    folder=$work/$GOOS-$GOARCH/sungrow-tui
    mkdir -p "$folder/docs"
    go build -trimpath -ldflags '-s -w' -o "$folder/sungrowctl" ./cmd/sungrowctl
    version=$(go version -m "$folder/sungrowctl" | awk '$1 == "mod" { print $3 }')
    if [[ $version != "$tag" ]]; then
        echo "Error: $target was built as $version, not $tag" >&2
        exit 1
    fi
    cp LICENSE README.md "$folder"
    cp docs/sungrow-tui.service "$folder/docs"
    # Go's own licence is the same as that of golang.org/x/sys, which is one of these.
    modules=$(go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' \
        ./cmd/sungrowctl | sort -u)
    while read -r module release dir; do
        printf '=== %s %s ===\n\n' "$module" "$release"
        cat "$dir"/LICENSE*
        if [[ -f $dir/NOTICE ]]; then
            cat "$dir/NOTICE"
        fi
        echo
    done <<< "$modules" > "$folder/THIRD_PARTY_LICENSES"
    tar -czf "dist/sungrow-tui-$GOOS-$GOARCH.tar.gz" --owner=0 --group=0 -C "$work/$GOOS-$GOARCH" sungrow-tui
done
cd dist
sha256sum -- *.tar.gz > SHA256SUMS
