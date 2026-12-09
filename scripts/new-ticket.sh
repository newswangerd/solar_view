#!/usr/bin/env bash
# Create a new ticket file from tickets/TEMPLATE.md.
#
# Usage: scripts/new-ticket.sh [id] [title]
#   Prompts for anything that wasn't passed as an argument.
#
# Ticket ID = <today's date>.<slugified id>, e.g. "Battery Temp!" -> 2026-12-09.battery-temp
# The file is tickets/<ticket id>.md.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
dir="$root/tickets"
today=$(date +%Y-%m-%d)

slugify() {
  printf '%s' "$1" | tr '[:upper:]' '[:lower:]' \
    | sed -E 's/[^a-z0-9]+/-/g; s/^-+//; s/-+$//' | cut -c1-50 | sed -E 's/-+$//'
}

ask() { # ask <prompt> -> prints answer; fails if stdin isn't a terminal
  if [ ! -t 0 ]; then
    echo "error: $1 not given and stdin is not a terminal" >&2
    exit 2
  fi
  local answer
  read -r -p "$1: " answer
  printf '%s' "$answer"
}

raw_id="${1:-}"
title="${2:-}"

while :; do
  [ -n "$raw_id" ] || raw_id=$(ask "Ticket id (short name, e.g. battery-temp)")
  slug=$(slugify "$raw_id")
  if [ -z "$slug" ]; then
    echo "The id must contain at least one letter or digit." >&2
  elif [ -e "$dir/$today.$slug.md" ]; then
    echo "tickets/$today.$slug.md already exists. Choose another id." >&2
  else
    break
  fi
  [ -t 0 ] || exit 1 # non-interactive: don't loop forever
  raw_id=""
done

id="$today.$slug"
[ -n "$title" ] || title=$(ask "Title [$raw_id]")
[ -n "$title" ] || title="$raw_id"

file="$dir/$id.md"

# Escape characters that are special in a sed replacement.
esc_title=$(printf '%s' "$title" | sed -e 's/[\\|&]/\\&/g')

sed -e "s|{{ID}}|$id|" -e "s|{{TITLE}}|$esc_title|" "$dir/TEMPLATE.md" > "$file"

echo "${file#"$root"/}"
