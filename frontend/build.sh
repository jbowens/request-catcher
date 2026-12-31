#!/bin/bash
set -e

# Run `npm ci` first to install the pinned version of parcel.
npx --no-install parcel build index.html --public-url=./assets/
npx --no-install parcel build root.html --public-url=./assets/

# Precompress the output. The server sends these copies to clients that
# accept gzip (see catcher/static.go).
find dist -type f \( -name '*.html' -o -name '*.js' -o -name '*.css' \) -exec gzip -9 -k -f -n {} +
gzip -9 -c -n favicon.ico > dist/favicon.ico.gz
