#!/usr/bin/env bash
# Fails when a Go function goes over a cap in .golangci.yml since $BASE_REF, or gets worse while already over it.
# Exits with 1 on violations and 2 when it cannot score the code.
set -euo pipefail

die() { printf 'check-complexity: %s\n' "$1" >&2; exit 2; }

BASE_REF="${BASE_REF:-origin/master}"
cd "$(git rev-parse --show-toplevel)"
base=$(git merge-base "$BASE_REF" HEAD) || die "cannot find the merge base of $BASE_REF and HEAD"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# score DIR REPORT: an issue from any other linter (typecheck) means that some functions may have no score
score() {
	(cd "$1" && golangci-lint run --allow-parallel-runners --enable-only gocyclo,gocognit --issues-exit-code 0 \
		--max-issues-per-linter 0 --max-same-issues 0 --uniq-by-line=false --show-stats=false \
		--output.json.path "$2") || die "cannot score $1"
	jq -r '.Issues[]? | select(.FromLinter != "gocyclo" and .FromLinter != "gocognit")
		| "\(.Pos.Filename):\(.Pos.Line): \(.Text)"' "$2" > "$tmp/unscored"
	[ ! -s "$tmp/unscored" ] || { cat "$tmp/unscored" >&2; die "cannot score $1"; }
}

mkdir "$tmp/base"
git archive "$base" | tar -x -C "$tmp/base"
cp .golangci.yml "$tmp/base/.golangci.yml"
score "$tmp/base" "$tmp/base.json"
score "$PWD" "$tmp/head.json"
# init and _ are the only names that Go lets repeat in one file
decls='^func (init|_)\('
{ git grep -nE "$decls" "$base" -- '*.go' || true; } | sed "s/^$base://" > "$tmp/base.decls"
{ git grep -nE --untracked "$decls" -- '*.go' || true; } > "$tmp/head.decls"
git -c core.quotePath=false diff -M --diff-filter=R --name-status "$base" -- '*.go' > "$tmp/renames"

# A name that repeats in a package (init) is matched by its file and its place among the declarations of that name there.
jq -nr --rawfile renames "$tmp/renames" --slurpfile base "$tmp/base.json" --slurpfile head "$tmp/head.json" \
	--rawfile basedecls "$tmp/base.decls" --rawfile headdecls "$tmp/head.decls" '
	def declarations:
		[split("\n")[] | capture("^(?<file>.+):(?<line>\\d+):func (?<name>init|_)\\(")?]
		| group_by([.file, .name]) | map({key: ([.[0].file, .[0].name] | tojson), value: map(.line | tonumber)}) | from_entries;
	def functions(moved; decls):
		[.[0].Issues[]?
		| (.Text | capture("complexity (?<score>\\d+) of func `(?<name>.+)` is high \\(> (?<cap>\\d+)\\)")
			// error("unknown message: " + .)) as $m
		| {linter: .FromLinter, file: .Pos.Filename, line: .Pos.Line, name: $m.name, score: ($m.score | tonumber), cap: $m.cap}
		| .line as $line | .place = ([decls[[.file, .name] | tojson][]? | select(. < $line)] | length)
		| .id = [.linter, (moved[.file] // .file), (.name | sub("^\\(\\*"; "(")), .place]];
	def package: [.id[0], (.id[1] | sub("[^/]*$"; "")), .id[2]];
	def ranked(repeated):
		map(.key = (if repeated[package | tojson] then .id else package end))
		| group_by(.key)
		| map(sort_by(-.score) | to_entries[] | {key: (.value.key + [.key] | tojson), value})
		| from_entries;
	([$renames | split("\n")[] | select(. != "") | split("\t") | {key: .[1], value: .[2]}] | from_entries) as $moved
	| ($base | functions($moved; $basedecls | declarations)) as $before
	| ($head | functions({}; $headdecls | declarations)) as $after
	| ([[$before, $after][] | group_by(package)[] | select(length > 1) | {key: (.[0] | package | tojson), value: true}]
		| from_entries) as $repeated
	| ($before | ranked($repeated)) as $old
	| $after | ranked($repeated) | to_entries[]
	| $old[.key].score as $was | .value
	| select($was == null or .score > $was)
	| "\(.file):\(.line): \(.name) has \(.linter) \(.score), " +
		if $was then "was \($was): it is over the cap of \(.cap), so it must not get worse" else "over the cap of \(.cap)" end
	' > "$tmp/violations" || die "cannot compare the scores"

if [ ! -s "$tmp/violations" ]; then
	echo "No Go function got too complex."
	exit 0
fi

cat "$tmp/violations"
if [ "${GITHUB_ACTIONS:-}" = "true" ]; then
	sed -E 's/^([^:]+):([0-9]+): /::error file=\1,line=\2::/' "$tmp/violations"
fi
printf '\n%d function score(s) too high. Split the functions or make them simpler.\n' "$(wc -l < "$tmp/violations")"
exit 1
