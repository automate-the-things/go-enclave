#!/bin/sh
# licence-check.sh <allowlist> <scope>=<sbom.json>...: fail naming every dependency in the CycloneDX SBOMs whose licence the allowlist does not allow for its scope. <scope> is shipped or build-test, the module's own scope; a component cyclonedx-gomod records as test-only (scope optional or excluded) is build-test in any module. The allowlist format is in its header comment (docs/licence-allowlist).
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -ge 2 ] || die "usage: $0 <allowlist> <shipped|build-test>=<sbom.json>..."
list=$1
shift
[ -f "$list" ] || die "allowlist '$list' does not exist"
command -v jq >/dev/null 2>&1 || die "jq is required"

TAB=$(printf '\t')
# allowed: the licence identifiers, one per line. exceptions: module TAB
# licence TAB scope, one per line.
allowed=
exceptions=
n=0
while IFS= read -r line || [ -n "$line" ]; do
  n=$((n + 1))
  case $line in ''|'#'*) continue ;; esac
  case $line in
    *"$TAB"*) die "$list:$n: tab in an entry; fields are separated by ' | '" ;;
    'licence '*)
      id=${line#licence }
      case $id in ''|*' '*) die "$list:$n: 'licence' takes one SPDX identifier: '$line'" ;; esac
      allowed="$allowed$id$NL" ;;
    'exception '*)
      rest=${line#exception }
      f1=${rest%% | *}; [ "$f1" != "$rest" ] || die "$list:$n: an exception has five fields separated by ' | ': '$line'"
      rest=${rest#* | }
      f2=${rest%% | *}; [ "$f2" != "$rest" ] || die "$list:$n: an exception has five fields separated by ' | ': '$line'"
      rest=${rest#* | }
      f3=${rest%% | *}; [ "$f3" != "$rest" ] || die "$list:$n: an exception has five fields separated by ' | ': '$line'"
      rest=${rest#* | }
      f4=${rest%% | *}; [ "$f4" != "$rest" ] || die "$list:$n: an exception has five fields separated by ' | ': '$line'"
      f5=${rest#* | }
      for f in "$f1" "$f2" "$f3" "$f4" "$f5"; do
        case $f in ''|' '*|*' ') die "$list:$n: an exception field is empty or padded: '$line'" ;; esac
      done
      case $f3 in shipped|build-test) ;; *) die "$list:$n: exception scope '$f3' is not shipped or build-test" ;; esac
      exceptions="$exceptions$f1$TAB$f2$TAB$f3$NL" ;;
    *) die "$list:$n: not a 'licence' or 'exception' entry: '$line'" ;;
  esac
done <"$list"
[ -n "$allowed" ] || die "$list lists no licence"

allowed_id() {
  case "$NL$allowed" in *"$NL$1$NL"*) return 0 ;; esac
  return 1
}

# allowed_expr: an SPDX expression entry: one allowed identifier, an OR of identifiers one of which is
# allowed, or an AND of identifiers all of which are. Anything else (WITH,
# brackets, a mix of AND and OR) needs an exception.
allowed_expr() {
  case $1 in *'('*|*')'*|*' WITH '*) return 1 ;; esac
  case $1 in
    *' OR '*' AND '*|*' AND '*' OR '*) return 1 ;;
    *' OR '*)
      rest=$1
      while :; do
        id=${rest%% OR *}
        allowed_id "$id" && return 0
        [ "$id" != "$rest" ] || return 1
        rest=${rest#* OR }
      done ;;
    *' AND '*)
      rest=$1
      while :; do
        id=${rest%% AND *}
        allowed_id "$id" || return 1
        [ "$id" != "$rest" ] || return 0
        rest=${rest#* AND }
      done ;;
    *) allowed_id "$1" ;;
  esac
}

# allowed_ids: SPDX identifiers joined by ' AND ', all of them allowed. An
# identifier never contains a space, so the split is exact.
allowed_ids() {
  rest=$1
  while :; do
    id=${rest%% AND *}
    allowed_id "$id" || return 1
    [ "$id" != "$rest" ] || return 0
    rest=${rest#* AND }
  done
}

# excepted MODULE LICENCE SCOPE: an exception names the module and licence,
# and its scope covers the use (shipped covers both).
excepted() {
  case "$NL$exceptions" in
    *"$NL$1$TAB$2${TAB}shipped$NL"*) return 0 ;;
    *"$NL$1$TAB$2${TAB}build-test$NL"*) [ "$3" = build-test ] && return 0 ;;
  esac
  return 1
}

bad=0
for arg in "$@"; do
  scope=${arg%%=*}
  sbom=${arg#*=}
  [ "$scope" != "$arg" ] || die "argument '$arg' is not <scope>=<sbom.json>"
  case $scope in shipped|build-test) ;; *) die "scope '$scope' in '$arg' is not shipped or build-test" ;; esac
  [ -f "$sbom" ] || die "SBOM '$sbom' does not exist: run 'make sbom'"
  # Exactly one CycloneDX 1.6 document: jq -s reads an empty or
  # whitespace-only file as no document, and two documents as two. Each
  # component gives its licence kind: expression (one SPDX expression), id
  # (SPDX identifiers, all of which must be allowed) or name (a free-form
  # licence name, or entries of mixed kinds: only an exception covers it).
  rows=$(jq -r -s '
    if length != 1 then error("not exactly one JSON document") else .[0] end
    | if (type != "object" or .bomFormat != "CycloneDX" or .specVersion != "1.6")
      then error("not a CycloneDX 1.6 BOM") else . end
    | (.components // [])[]
    | [ .name, (.version // "unknown"), (.scope // "required") ]
      + ( (.licenses // []) as $l
          | if ($l | length) == 0 then ["id", "NOASSERTION"]
            elif ($l | length) == 1 and ($l[0].expression | type) == "string"
              then ["expression", $l[0].expression]
            elif all($l[]; (.license.id | type) == "string"
                           and (.license.id | test("^[A-Za-z0-9.-]+$")))
              then ["id", ([$l[].license.id] | join(" AND "))]
            else ["name", ([$l[] | (.expression // .license.id // .license.name // "NOASSERTION")]
                           | join(" AND "))]
            end )
    | @tsv' "$sbom") || die "'$sbom' is not one CycloneDX 1.6 JSON document"
  while IFS="$TAB" read -r mod ver cscope kind lic; do
    [ -n "$mod" ] || continue
    use=$scope
    case $cscope in optional|excluded) use=build-test ;; esac
    note=
    case $kind in
      expression) allowed_expr "$lic" && continue ;;
      id) allowed_ids "$lic" && continue ;;
      *) note=" (a licence name, which is never read as an SPDX expression)" ;;
    esac
    excepted "$mod" "$lic" "$use" && continue
    echo "$prog: $mod@$ver: licence '$lic' is not allowed for $use use ($sbom)$note; add it to $list only as an owner-approved exception" >&2
    bad=1
  done <<EOF
$rows
EOF
done
[ "$bad" -eq 0 ] || exit 1
echo "$prog: every dependency's licence is allowed"
