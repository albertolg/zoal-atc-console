#!/bin/zsh
# Starts the ZOAL ATC console with the config.yaml in this folder.
cd "${0:A:h}" || exit 1
echo "Starting the ZOAL ATC console. It reads X-Plane's airports first, which"
echo "can take a minute. It is ready when it prints a line that starts"
echo "with \"aircraft\". Keep this window open. Press Control-C to stop."
echo
exec ./programs/console-mac -config config.yaml "$@"
