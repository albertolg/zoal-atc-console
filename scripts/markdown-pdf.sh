#!/bin/bash
# Prints a Markdown file as a PDF: marked turns it into HTML, and a headless
# Chrome prints that with the given stylesheet.
#
#   scripts/markdown-pdf.sh guide.md style.css guide.pdf
set -euo pipefail

markdown=$1 style=$2 pdf=$3
chrome=${CHROME:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}
[ -x "$chrome" ] || { echo "markdown-pdf: no Chrome at $chrome; set CHROME" >&2; exit 1; }

# A profile of its own: with the person's, a Chrome already open takes the
# request and prints nothing.
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
title=$(sed -n 's/^# //p' "$markdown" | head -1)
{
	printf '<!doctype html><html lang="en"><meta charset="utf-8"><title>%s</title><style>\n' "$title"
	cat "$style"
	printf '</style><body>\n'
	npx --yes marked@17.0.1 --gfm <"$markdown"
} >"$work/page.html"

rm -f "$pdf"
"$chrome" --headless=new --disable-gpu --no-first-run --user-data-dir="$work/profile" \
	--no-pdf-header-footer --print-to-pdf="$work/page.pdf" "file://$work/page.html" 2>"$work/chrome.log" ||
	{ cat "$work/chrome.log" >&2; exit 1; }
[ -s "$work/page.pdf" ] || { echo "markdown-pdf: Chrome printed nothing" >&2; cat "$work/chrome.log" >&2; exit 1; }
mv "$work/page.pdf" "$pdf"
