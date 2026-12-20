#!/usr/bin/env bash
# Tests check-complexity.sh with the real linter and the repo's own .golangci.yml, on throwaway git repos.
# Needs the custom golangci-lint on PATH: run it with `make test-complexity`.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
unset GITHUB_ACTIONS BASE_REF

failed=0
count=0

siblings() {
	local i
	for ((i = 0; i < $1; i++)); do printf '\tif x == %d {\n\t\tx++\n\t}\n' "$i"; done
}

# flat NAME N: N sibling ifs score gocyclo N+1 and gocognit N
flat() {
	printf 'func %s {\n\tx := 0\n' "$1"
	siblings "$2"
	printf '}\n\n'
}

# nested NAME N: 5 ifs inside each other plus N siblings score gocyclo 6+N and gocognit 15+N
nested() {
	local i
	printf 'func %s {\n\tx := 0\n' "$1"
	for ((i = 0; i < 5; i++)); do printf 'if x > %d {\n' "$i"; done
	printf 'x++\n}}}}}\n'
	siblings "$2"
	printf '}\n\n'
}

# gofile PATH: writes stdin as a Go file whose package is named after its folder
gofile() {
	mkdir -p "$(dirname "$1")"
	{ printf 'package %s\n\n' "$(basename "$(dirname "$1")")"; cat; } > "$1"
}

commit() { git add -A && git -c user.name=t -c user.email=t@example.com commit -qm "$1"; }

# start: opens a new repo whose files up to `base` are the PR base
start() {
	count=$((count + 1))
	mkdir "$TMP/$count" && cd "$TMP/$count"
	git init -q -b master
	cp "$ROOT/.golangci.yml" .
	printf 'module example.com/fixture\n\ngo 1.25\n' > go.mod
	gofile keep/keep.go <<< 'func Keep() {}'
}
base() { commit base && git checkout -qb pr; }

# expect EXIT DESCRIPTION [TEXT...]: commits the PR, runs the check, and wants that exit code and every TEXT in the output
expect() {
	local want=$1 desc=$2 got=0 out text
	shift 2
	commit pr
	out=$(BASE_REF=master "$HERE/check-complexity.sh" 2>&1) || got=$?
	local ok=1
	[ "$got" -eq "$want" ] || ok=0
	for text in "$@"; do [[ "$out" == *"$text"* ]] || ok=0; done
	if [ "$ok" -eq 1 ]; then
		printf 'ok   %s\n' "$desc"
	else
		printf 'FAIL %s: exit %d, want %d and text: %s\n%s\n' "$desc" "$got" "$want" "$*" "$out"
		failed=1
	fi
}

# --- New functions ---
start; base
{ flat 'AtCyclo()' 14; nested 'AtCognit()' 5; } | gofile a/a.go
expect 0 "new functions at 15 and 20 pass"

start; base
flat 'Big()' 15 | gofile a/a.go
expect 1 "a new function with gocyclo 16 fails" "a/a.go:3" "Big" "gocyclo 16"

start; base
nested 'Deep()' 6 | gofile a/a.go
expect 1 "a new function with gocognit 21 fails" "a/a.go:3" "Deep" "gocognit 21"

start
flat 'Big()' 19 | gofile a/a.go; base
flat 'Big()' 1 | gofile a/a.go; flat 'Big()' 19 | gofile b/b.go
expect 1 "a new function does not inherit the score of its namesake in another package" "b/b.go:3" "gocyclo 20"

start
{ echo 'type A struct{}'; echo 'type B struct{}'; flat '(a A) Run()' 19; } | gofile a/a.go; base
{ echo 'type A struct{}'; echo 'type B struct{}'; flat '(a A) Run()' 1; } | gofile a/a.go
flat '(b B) Run()' 19 | gofile a/b.go
expect 1 "a new method does not inherit the score of its namesake on another type" "a/b.go:3" "gocyclo 20"

start
flat 'init()' 19 | gofile a/a.go; base
flat 'init()' 16 | gofile a/b.go
expect 1 "a second init over the cap fails" "a/b.go:3" "gocyclo 17"

# --- Existing functions that get worse ---
start
flat 'Big()' 17 | gofile a/a.go; base
flat 'Big()' 18 | gofile a/a.go
expect 1 "a gocyclo regression above the cap fails" "Big" "gocyclo 19" "was 18"

start
nested 'Deep()' 7 | gofile a/a.go; base
nested 'Deep()' 8 | gofile a/a.go
expect 1 "a gocognit regression above the cap fails" "Deep" "gocognit 23" "was 22"

start
flat 'Grow()' 14 | gofile a/a.go; base
flat 'Grow()' 15 | gofile a/a.go
expect 1 "an existing function that goes over the cap fails" "Grow" "gocyclo 16"

start
flat 'Mixed()' 22 | gofile a/a.go; base
nested 'Mixed()' 11 | gofile a/a.go
expect 1 "a better gocyclo does not pay for a worse gocognit" "Mixed" "gocognit 26" "was 22"

start
nested 'Mixed()' 11 | gofile a/a.go; base
flat 'Mixed()' 22 | gofile a/a.go
expect 1 "a better gocognit does not pay for a worse gocyclo" "Mixed" "gocyclo 23" "was 17"

start
{ flat 'Better()' 20; flat 'Worse()' 17; } | gofile a/a.go; base
{ flat 'Better()' 14; flat 'Worse()' 18; } | gofile a/a.go
expect 1 "a better function does not pay for a worse one" "Worse" "gocyclo 19" "was 18"

# --- Existing functions that improve or stay the same ---
start
{ flat 'Big()' 25; nested 'Deep()' 9; } | gofile a/a.go; base
{ echo 'var Unrelated = 1'; flat 'Big()' 25; nested 'Deep()' 9; } | gofile a/a.go
expect 0 "unchanged functions above the caps pass"

start
{ flat 'Big()' 25; nested 'Deep()' 9; } | gofile a/a.go; base
{ flat 'Big()' 24; nested 'Deep()' 8; } | gofile a/a.go
expect 0 "functions that improve but stay above the caps pass"

start
flat 'Big()' 25 | gofile a/a.go; base
flat 'Big()' 3 | gofile a/a.go
expect 0 "a function that improves to below the caps passes"

start
flat 'Small()' 5 | gofile a/a.go; base
flat 'Small()' 14 | gofile a/a.go
expect 0 "a function may grow up to the caps"

start
{ flat 'Big()' 25; flat 'Other()' 1; } | gofile a/a.go; base
flat 'Other()' 1 | gofile a/a.go; flat 'Big()' 25 | gofile a/b.go
expect 0 "a function moved to another file of its package is not new"

start
flat 'Big()' 25 | gofile a/a.go; base
git mv a b
expect 0 "a function in a package that moved is not new"

start
{ echo 'type T struct{}'; flat '(t T) Run()' 19; } | gofile a/a.go; base
{ echo 'type T struct{}'; flat '(t *T) Run()' 19; } | gofile a/a.go
expect 0 "a method that switches to a pointer receiver is not new"

# --- How the two sides are scored ---
start
printf 'version: "2"\nlinters:\n  settings:\n    gocyclo:\n      min-complexity: 30\n' > .golangci.yml
flat 'Big()' 19 | gofile a/a.go; base
cp "$ROOT/.golangci.yml" .
expect 0 "the base is scored with the settings of the PR"

start
flat 'Big()' 25 | gofile a/a.go; base
gofile c/c.go <<< 'func C() {}'; commit change
git checkout -q master; flat 'Big()' 17 | gofile a/a.go; commit "improve on master"
git checkout -q pr; gofile d/d.go <<< 'func D() {}'
expect 0 "an improvement made on master after the branch point is not a regression"

start
for ((i = 0; i < 60; i++)); do flat "Big$i()" 17; done | gofile a/a.go; base
{ for ((i = 0; i < 60; i++)); do flat "Big$i()" 17; done; flat 'Last()' 16; } | gofile a/a.go
expect 1 "the linter's output limits do not hide a violation" "Last" "gocyclo 17"

start; base
{ flat 'Big()' 30; echo 'func Broken( {'; } | gofile a/a.go
expect 2 "code that the linter cannot read is an error, not a pass" "cannot score"

start
{ flat 'Big()' 30; echo 'func Broken( {'; } | gofile a/a.go; base
flat 'Big()' 30 | gofile a/a.go
expect 2 "a base that the linter cannot read is an error" "cannot score"

[ "$count" -gt 0 ] && [ "$failed" -eq 0 ] && printf '\nAll %d complexity check tests passed.\n' "$count"
exit "$failed"
