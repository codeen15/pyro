#!/usr/bin/env bash
# Shared helpers, sourced by build.sh and by the workflows so that every reader of a plugin's
# manifest and metadata agrees. Source it from the repository root: `. scripts/lib.sh`.

# yaml_scalar <file> <key>: a top-level `key: value` with one pair of quotes and a trailing
# comment removed.
yaml_scalar() {
  sed -n -E "s/^$2:[[:space:]]*//p" "$1" | head -n 1 |
    sed -E 's/[[:space:]]+#.*$//; s/^"(.*)"$/\1/; s/^'"'"'(.*)'"'"'$/\1/; s/[[:space:]]+$//'
}

# valid_name <name>: what a plugin folder may be called.
# (A bash regex anchors at the ends of the whole string; grep would match line by line and
# accept a name with a newline in it.)
valid_name() {
  [[ $1 =~ ^[a-z0-9][a-z0-9-]{0,62}$ ]]
}

# valid_author <author>: the same rule as ValidAuthor in pkg/engine/plugin/sign.go.
valid_author() {
  [ "${#1}" -le 100 ] && [[ $1 =~ ^[A-Za-z0-9._:@/+-]+$ ]]
}

# plugin_manifest_field <plugin> <key> / plugin_meta_field <plugin> <key>: read plugins/<plugin>/.
plugin_manifest_field() { yaml_scalar "plugins/$1/pyro-plugin.yaml" "$2"; }
plugin_meta_field() { yaml_scalar "plugins/$1/plugin.meta.yaml" "$2"; }

# plugin_archive <dir> <plugin>: where build.sh writes (and publish signs) a plugin's archive.
plugin_archive() { printf '%s/%s-%s.pyro-plugin' "$1" "$2" "$(plugin_manifest_field "$2" version)"; }
