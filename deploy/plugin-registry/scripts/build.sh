#!/usr/bin/env bash
# Build, pack and check plugins.
#
#   scripts/build.sh <out-dir> [plugin...]
#
# For each plugins/<name>/ (or only the ones named) this
#   1. checks plugin.meta.yaml has a valid `author: github:<handle>`,
#   2. builds the module when the folder has a go.mod (GOOS=wasip1 GOARCH=wasm),
#   3. packs <out-dir>/<name>-<version>.pyro-plugin with `pyro plugin pack`,
#   4. installs the archive into a throwaway PYRO_PLUGINS_DIR to prove it loads,
#   5. runs `pyro plugin test` when plugins/<name>/test.args exists (one line of arguments).
# (Inside build_one every command ends in `|| return 1`: errexit is off in a function called from `if`.)
# It stops at the first failure and names the plugin. `pyro` must be on PATH.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

if [ $# -lt 1 ]; then
  echo "usage: build.sh <out-dir> [plugin...]" >&2
  exit 2
fi
out=$1
shift
mkdir -p "$out"
out=$(cd "$out" && pwd)

if [ $# -gt 0 ]; then
  names=("$@")
else
  names=()
  for d in "$root"/plugins/*/; do
    [ -d "$d" ] && names+=("$(basename "$d")")
  done
fi
if [ ${#names[@]} -eq 0 ]; then
  echo "no plugins found under $root/plugins" >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# yaml_scalar <file> <key>: a top-level `key: value` with quotes and a trailing comment removed.
yaml_scalar() {
  sed -n -E "s/^$2:[[:space:]]*//p" "$1" | head -n 1 |
    sed -E 's/[[:space:]]+#.*$//; s/^"(.*)"$/\1/; s/^'"'"'(.*)'"'"'$/\1/; s/[[:space:]]+$//'
}

# The same rule as ValidAuthor in pkg/engine/plugin/sign.go.
valid_author() {
  [ -n "$1" ] && [ "${#1}" -le 100 ] && printf '%s' "$1" | grep -Eq '^[A-Za-z0-9._:@/+-]+$'
}

build_one() {
  local name=$1 dir=$root/plugins/$1
  [ -d "$dir" ] || { echo "no such plugin folder: plugins/$name" >&2; return 1; }
  [ -f "$dir/pyro-plugin.yaml" ] || { echo "plugins/$name/pyro-plugin.yaml is missing" >&2; return 1; }
  [ -f "$dir/plugin.meta.yaml" ] || { echo "plugins/$name/plugin.meta.yaml is missing" >&2; return 1; }

  local author
  author=$(yaml_scalar "$dir/plugin.meta.yaml" author)
  if ! valid_author "$author"; then
    echo "plugins/$name/plugin.meta.yaml: author must look like github:<handle> (letters, digits and ._:@/+- only, at most 100 characters); got '$author'" >&2
    return 1
  fi

  local mname version module
  mname=$(yaml_scalar "$dir/pyro-plugin.yaml" name)
  version=$(yaml_scalar "$dir/pyro-plugin.yaml" version)
  module=$(yaml_scalar "$dir/pyro-plugin.yaml" module)
  if [ "$mname" != "$name" ]; then
    echo "plugins/$name: the manifest name is '$mname'; the folder must be named after the plugin" >&2
    return 1
  fi

  if [ -f "$dir/go.mod" ]; then
    case "$module" in
      ""|/*|*..*) echo "plugins/$name: manifest module '$module' must be a file inside the plugin folder" >&2; return 1 ;;
    esac
    (cd "$dir" && GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -buildmode=c-shared -ldflags="-s -w" -o "$module" .) || return 1
  fi

  local archive=$out/$name-$version.pyro-plugin
  pyro plugin pack "$dir" -o "$archive" || return 1

  # Never reach for the network or the user's own plugins while checking.
  local plugins=$work/installed-$name
  mkdir -p "$plugins"
  PYRO_PLUGINS_DIR=$plugins PYRO_PLUGIN_OFFICIAL=off PYRO_PLUGIN_SOURCES= PYRO_PLUGIN_INDEX= \
    pyro plugin install "$archive" --yes || return 1

  if [ -f "$dir/test.args" ]; then
    local args
    read -r -a args <"$dir/test.args"
    PYRO_PLUGINS_DIR=$plugins PYRO_PLUGIN_OFFICIAL=off PYRO_PLUGIN_SOURCES= PYRO_PLUGIN_INDEX= \
      pyro plugin test "$name" "${args[@]}" || return 1
  fi
}

for name in "${names[@]}"; do
  echo "==> $name"
  if ! build_one "$name"; then
    echo "FAILED: plugin '$name'" >&2
    exit 1
  fi
done
echo "built ${#names[@]} plugin(s) into $out"
