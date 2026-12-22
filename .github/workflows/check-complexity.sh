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

mkdir "$tmp/base" "$tmp/head"
git archive "$base" | tar -x -C "$tmp/base"
cp .golangci.yml "$tmp/base/.golangci.yml"
score "$tmp/base" "$tmp/base.json"
# Score a copy of the working tree without the files in .gitignore, because golangci-lint would read them too
git ls-files -z --cached --others --exclude-standard |
	while IFS= read -r -d '' file; do
		if [ -e "$file" ]; then printf '%s\0' "$file"; fi # skip files deleted but not staged
	done | tar --null -T - -cf - | tar -xf - -C "$tmp/head" || die "cannot copy the working tree"
score "$tmp/head" "$tmp/head.json"
# Every function declaration, to find names that repeat in a folder: init, or one name in both foo and foo_test
{ git grep -nE '^func ' "$base" -- '*.go' || true; } | sed "s/^$base://" > "$tmp/base.decls"
{ git grep -nE --untracked '^func ' -- '*.go' || true; } > "$tmp/head.decls"
git -c core.quotePath=false diff -M --diff-filter=R --name-status "$base" -- '*.go' > "$tmp/renames"

# A name that repeats in a folder is matched by its file and its place among the declarations of that name there.
jq -nr --rawfile renames "$tmp/renames" --slurpfile base "$tmp/base.json" --slurpfile head "$tmp/head.json" \
	--rawfile basedecls "$tmp/base.decls" --rawfile headdecls "$tmp/head.decls" '
	def folder: sub("[^/]*$"; "");
	def declarations(moved):
		[split("\n")[]
		| capture("^(?<file>[^:]+):(?<line>\\d+):func (\\((\\w+\\s+)?\\*?(?<recv>\\w+)[^)]*\\)\\s*)?(?<fn>\\w+)")?
		| {file, line: (.line | tonumber), fn: (if .recv then "(\(.recv)).\(.fn)" else .fn end)}
		| .where = ([(moved[.file] // .file | folder), .fn] | tojson)];
	def functions(moved; decls):
		(decls | group_by([.file, .fn]) | map({key: ([.[0].file, .[0].fn] | tojson), value: map(.line)}) | from_entries) as $lines
		| [.[0].Issues[]?
		| (.Text | capture("complexity (?<score>\\d+) of func `(?<name>.+)` is high \\(> (?<cap>\\d+)\\)")
			// error("unknown message: " + .)) as $m
		| {linter: .FromLinter, file: .Pos.Filename, line: .Pos.Line, name: $m.name, score: ($m.score | tonumber), cap: $m.cap}
		| .fn = (.name | sub("^\\(\\*"; "("))
		| .line as $line | .place = ([$lines[[.file, .fn] | tojson][]? | select(. < $line)] | length)
		| .where = ([(moved[.file] // .file | folder), .fn] | tojson)
		| .id = [.linter, (moved[.file] // .file), .fn, .place]];
	def ranked(repeated):
		map(.key = (if repeated[.where] then .id else [.linter, .where] end))
		| group_by(.key)
		| map(sort_by(-.score) | to_entries[] | {key: (.value.key + [.key] | tojson), value})
		| from_entries;
	([$renames | split("\n")[] | select(. != "") | split("\t") | {key: .[1], value: .[2]}] | from_entries) as $moved
	| ($basedecls | declarations($moved)) as $basedecls
	| ($headdecls | declarations({})) as $headdecls
	| ($base | functions($moved; $basedecls)) as $before
	| ($head | functions({}; $headdecls)) as $after
	| ([[$basedecls, $headdecls][] | group_by(.where)[] | select(length > 1) | {key: .[0].where, value: true}]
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
