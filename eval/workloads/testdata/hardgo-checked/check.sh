#!/bin/sh
# Runs this directory's test for each package the walk has written so far, from the module root.
# These are checks no cycle wrote, and not the acceptance tests. The first attempt is not told about them; a retry is told this script's path with the failure, and could read them.
checks=$(dirname "$0")
for package in item*/; do
	package=${package%/}
	test -f "$checks/$package/zz_gate_test.go" || continue
	cp "$checks/$package/zz_gate_test.go" "$package/" || exit 1
	go test -race -count=1 -timeout 60s -run '^TestGate' "./$package/"
	status=$?
	rm -f "$package/zz_gate_test.go"
	test "$status" -eq 0 || exit 1
done
