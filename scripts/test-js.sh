#!/bin/sh
# Runs the tests of the pure functions in the web page's JavaScript (pkg/server/static) with node's
# own test runner; nothing to install. Needs node 20 or newer.
set -eu
cd "$(dirname "$0")/.."
exec node --test scripts/js-tests/
