#!/bin/sh
# Copyright (c) HashiCorp, Inc.
# SPDX-License-Identifier: MPL-2.0

# The entry point of the image "miso:local". If the first argument is a flag
# or a miso command, the script runs miso. Otherwise it runs the arguments
# as a command, for example "curl".
set -e

if [ "${1#-}" != "$1" ]; then
  set -- miso "$@"
elif [ -n "$1" ] && miso "$1" --help 2>&1 | grep -q "^Usage: miso $1"; then
  set -- miso "$@"
fi

exec "$@"
