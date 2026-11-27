#! /bin/bash
# Renders the talk to talk/index.html; open it and use the arrow keys.
cd "$(dirname "$0")" || exit 1
pandoc --highlight-style tango --mathml --template ./template.html \
	-t html5 talk.md -s -o index.html
