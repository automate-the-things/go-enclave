#!/bin/sh
# approved-breaks.sh [--check] <vX.Y.Z[-pre]>: move the release's approved breaks from `breaks` to `released` and write each into [Unreleased], or with --check refuse while `breaks` holds one; refuse an entry of an earlier release either way; run from the repository root.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

list=docs/public-surface-stability/approved-breaks.json
changelog=CHANGELOG.md
spec=docs/SPEC.md

check=
if [ "${1-}" = --check ]; then check=yes; shift; fi
[ $# -eq 1 ] || die "usage: $0 [--check] <vX.Y.Z[-pre]>"
version=$1
matches "$version" "$VERSION_RE" || die "'$version' is not vX.Y.Z[-pre]"
command -v jq >/dev/null 2>&1 || die "jq is required"
[ -f "$list" ] || die "$list not found (run from the repository root)"

# The form build/ci/buildgates/approved_breaks_test.go requires, apart from the
# surface: that test alone compares it with the modules of the tree.
number='(0|[1-9][0-9]*)'
ident='(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)'
problems=$(jq -r -s --arg release "\\Av$number\\.$number\\.$number(-$ident(\\.$ident)*)?\\z" '
  ["surface", "change", "release", "reason", "replacement", "approval"] as $fields
  | if length != 1 or (.[0] | type) != "object" then "it does not hold one JSON object"
    else .[0] as $list
    | (($list | keys_unsorted) - ["breaks", "released"] | .[] | "unknown part \(tojson)"),
      ("breaks", "released" | . as $part
        | if ($list[$part] | type) != "array" then "part \(tojson) is missing or is no array"
          else $list[$part] | to_entries[] | "\($part)[\(.key)]: " as $at | .value as $entry
            | if ($entry | type) != "object" then $at + "not an object"
              else
                ($fields[] | select(($entry[.] | type) != "string" or ($entry[.] | test("\\S") | not))
                  | $at + "field \(tojson) is missing, empty or no string"),
                (($entry | keys_unsorted) - $fields | .[] | $at + "unknown field \(tojson)"),
                ($entry.release | select(type == "string" and (test($release) | not))
                  | $at + "release \(tojson) is not a version vX.Y.Z[-pre]")
              end
          end)
    end' "$list" 2>&1) || die "$list is not valid JSON: $problems"
[ -z "$problems" ] || die "$list is not valid:$NL$problems"

# The entries of a release that was cut are in `released`. One of an earlier
# release left in `breaks` would ship in this version without its notes.
order=$(jq -r '
  .breaks | to_entries[]
  | "\(.value.release) breaks[\(.key)] (\(.value.surface | tojson), \(.value.change | tojson)): release \(.value.release)"' "$list" |
  semver_order "$version")
stale=$(printf '%s\n' "$order" | sed -n 's/^1 [^ ]* //p')
[ -z "$stale" ] || die "$list holds approved breaks of releases before $version that no release commit moved to released; change the release of each to $version:$NL$stale"

if [ -n "$check" ]; then
  held=$(jq -r --arg version "$version" '
    .breaks | to_entries[] | select(.value.release == $version)
    | "breaks[\(.key)] (\(.value.surface | tojson), \(.value.change | tojson))"' "$list")
  [ -z "$held" ] || die "$list still holds approved breaks of $version that no release commit moved to released:$NL$held"
  exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf -- "${tmp:?}"' EXIT

# Two lines for each entry of the release: its name for a message, then its
# changelog entry, which is empty when a control character is left in it.
# White space becomes one space, and the change is a code span whose fence is
# longer than any run of backticks in it.
jq -r --arg version "$version" '
  def flat: gsub("\\s+"; " ") | ltrimstr(" ") | rtrimstr(" ");
  def clause: flat | if test("[^.]\\.\\z") then .[:-1] | rtrimstr(" ") else . end;
  def code: flat | ([scan("`+") | length] | max // 0) as $run | ("`" * ($run + 1)) as $fence
    | (if $run > 0 then " " else "" end) as $pad | $fence + $pad + . + $pad + $fence;
  .breaks | to_entries[] | select(.value.release == $version)
  | "breaks[\(.key)] (\(.value.surface | tojson), \(.value.change | tojson))",
    (.value
      | (if .surface == "sealing envelope"
         then "sealing: the blobs of release \(.change | code) no longer open"
         else "public-surface-stability: \(.change | code) in \(.surface | flat)" end) as $break
      | "- **BREAKING** \($break); reason: \(.reason | clause); use instead: \(.replacement | clause); see [Upgrading](docs/README.md#upgrading)."
      | if test("[[:cntrl:]]") then "" else . end)' "$list" > "${tmp:?}/breaks"
if [ ! -s "$tmp/breaks" ]; then
  echo "$prog: $list holds no approved break of $version; nothing to do"
  exit 0
fi

[ -f "$changelog" ] || die "$changelog not found (run from the repository root)"
[ -f "$spec" ] || die "$spec not found (run from the repository root)"

# Each changelog entry passes the form check alone, on a scratch tree, so a
# refusal names the approved break it is about.
mkdir "$tmp/docs"
cp "$spec" "$tmp/docs/SPEC.md"
count=0
while IFS= read -r name && IFS= read -r entry; do
  [ -n "$entry" ] || die "$list: $name holds a control character; no changelog entry can be written from it"
  printf '# Changelog\n\n## [Unreleased]\n\n### Changed\n\n%s\n' "$entry" > "${tmp:?}/CHANGELOG.md"
  why=$(cd "$tmp" && sh "$here/changelog-assemble.sh" --check 2>&1 </dev/null) ||
    die "$list: $name makes no valid changelog entry; keep its reason and its replacement to one sentence each:$NL$why"
  printf '%s\n' "$entry" >> "${tmp:?}/entries"
  count=$((count + 1))
done < "$tmp/breaks"

# The entries go to the end of [Unreleased], under a heading of their own:
# changelog-assemble.sh joins the subsections of one name, and still refuses
# text that stands outside one.
ENTRIES=$tmp/entries awk '
  function add(   line) {
    if (last !~ /^[ \t]*$/) print ""
    print "### Changed"; print ""
    while ((getline line < ENVIRON["ENTRIES"]) > 0) print line
    inside = 0; added = 1
  }
  inside && /^## / { add(); print "" }
  { print; last = $0 }
  !added && /^## +\[Unreleased\][ \t]*$/ { inside = 1 }
  END { if (inside) add(); exit !added }
' "$changelog" > "${tmp:?}/changelog" || die "$changelog has no ## [Unreleased] heading"
jq --arg version "$version" '
  .released += [.breaks[] | select(.release == $version)]
  | .breaks |= map(select(.release != $version))' "$list" > "${tmp:?}/list"

# Nothing is written before this line; cat keeps the files' modes.
cat "$tmp/changelog" > "${changelog:?}"
cat "$tmp/list" > "${list:?}"
echo "$prog: moved $count approved break(s) of $version to released and wrote them into $changelog"
