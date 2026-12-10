# CI test groups

`ci/test-core.json` puts the packages of the main module into test groups.

- `zmake test` runs the groups in `GOTEST_GROUP`. The default is all groups.
- `zmake test-quick` runs the `quick` group. `zmake verify` runs it.
- `zmake test-modules` runs the tests of each other Go module, for example
  `api` and `sdk`.
- `zmake missing` fails when a package with Go code is in no group. Add each
  new package to a group.

`scripts/test.sh` reads a group with `tools/missing`. It runs the tests with
gotestsum. A failed test runs again, up to 2 times. The file
`bin/reports/test-reruns-<group>.txt` lists each test that passed only on a
rerun. Add each one to the bug register in the OKF wiki.
