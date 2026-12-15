#!/bin/sh
# Deterministic local review-pack builder (no network, no LLM).
# Usage: scripts/review-pack.sh [--change NAME] [--no-principles] [--domain|--no-domain] [--include PATH]...
set -eu

ROOT=$(git rev-parse --show-toplevel 2>/dev/null) || {
  echo "review-pack: run inside a Git repository" >&2
  exit 1
}
cd "$ROOT"

CHANGE=""
WITH_PRINCIPLES=1
DOMAIN_MODE=auto
INCLUDE_PATHS=""
TMP_SPECS=""
cleanup() {
  if [ -n "$TMP_SPECS" ]; then rm -f "$TMP_SPECS"; fi
}
trap cleanup 0 HUP INT TERM

die() {
  echo "review-pack: $*" >&2
  exit 1
}

usage() {
  cat <<'EOF'
Usage: scripts/review-pack.sh [--change NAME] [--no-principles] [--domain|--no-domain] [--include PATH]...

Builds a self-contained review pack from the current working tree:
- git diff HEAD (staged + unstaged tracked changes);
- allowed untracked files (secrets, local data, generated/ignored files are skipped);
- OpenSpec artifacts for --change, if provided;
- product principles and applicable project rules.

Sensitive/restricted paths, binary and non-regular files are skipped consistently
for tracked, staged, untracked content and rule/change artifacts and listed in
COVERAGE GAPS. Git errors are fatal: an incomplete pack is never reported as
complete. Use --include PATH to explicitly include a restricted non-binary path
(marked in the pack).

Writes to stdout; redirect to a temp file outside the repository or paste into the reviewer task.
Do not redirect output into a tracked/untracked file inside the repository: it would be included in the pack.
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --change)
      [ $# -ge 2 ] || { echo "review-pack: --change needs a name" >&2; exit 2; }
      CHANGE=$2
      shift 2
      ;;
    --include)
      [ $# -ge 2 ] || { echo "review-pack: --include needs a path" >&2; exit 2; }
      case "$2" in
        /*|*..*) echo "review-pack: invalid --include path: $2" >&2; exit 2 ;;
      esac
      INCLUDE_PATHS="${INCLUDE_PATHS}${2}
"
      shift 2
      ;;
    --no-principles)
      WITH_PRINCIPLES=0
      shift
      ;;
    --domain)
      DOMAIN_MODE=yes
      shift
      ;;
    --no-domain)
      DOMAIN_MODE=no
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "review-pack: unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [ -n "$CHANGE" ]; then
  case "$CHANGE" in
    *[!A-Za-z0-9._-]*|.*|*..*)
      echo "review-pack: invalid change name: $CHANGE" >&2
      exit 2
      ;;
  esac
  [ -d "openspec/changes/$CHANGE" ] || {
    echo "review-pack: change not found: openspec/changes/$CHANGE" >&2
    exit 2
  }
fi

is_sensitive() {
  case "$1" in
    .env|.env.*|*/.env|*/.env.*|*.env|*.env.*)
      case "$1" in
        *.env.example|*/.env.example) return 1 ;;
        *) return 0 ;;
      esac
      ;;
    auth.json|*/auth.json|credentials.json|*/credentials.json|*credentials*.json|service-account*.json|*/service-account*.json|*.pem|*.key|*.p12|*.pfx|*.jks|*.kdbx|id_rsa*|id_ed25519*)
      return 0
      ;;
    *secret*.yml|*secret*.yaml|*secret*.txt|*secret*.ini|*secret*.cfg|*Secret*.yml|*Secret*.yaml|*Secret*.txt|*Secret*.ini|*Secret*.cfg)
      return 0
      ;;
    secrets/*|*/secrets/*|.ssh/*|*/.ssh/*|.aws/*|*/.aws/*|.docker/config.json|*/.docker/config.json|.git/*)
      return 0
      ;;
    .npmrc|*/.npmrc|.netrc|*/.netrc|.pgpass|*/.pgpass|.envrc|*/.envrc|.htpasswd|*/.htpasswd|.gitconfig|*/.gitconfig|.pypirc|*/.pypirc|.yarnrc|*/.yarnrc|.dockercfg|*/.dockercfg|*.local.json|*/*.local.json)
      return 0
      ;;
    data/*|data.local/*|.git/*|*/node_modules/*|node_modules/*|frontend/dist/*|frontend/node_modules/*)
      return 0
      ;;
  esac
  return 1
}

is_binary_path() {
  case "$1" in
    *.png|*.jpg|*.jpeg|*.gif|*.webp|*.ico|*.pdf|*.zip|*.gz|*.tgz|*.woff|*.woff2|*.ttf|*.db|*.sqlite|*.so|*.dylib|*.dll|*.exe)
      return 0
      ;;
  esac
  return 1
}

is_included() {
  [ -n "$INCLUDE_PATHS" ] || return 1
  printf '%s\n' "$INCLUDE_PATHS" | grep -Fxq -e "$1"
}

is_restricted() {
  if is_sensitive "$1"; then
    if is_included "$1"; then return 1; fi
    return 0
  fi
  return 1
}

# Classifies a path before any summary/content decision.
# $1 path, $2 tracked|untracked|artifact; result is in RP_STATUS:
# restricted|nonregular|binary|included|normal
classify_path() {
  RP_STATUS=normal
  if is_restricted "$1"; then
    RP_STATUS=restricted
    return 0
  fi
  case "$2" in
    untracked|artifact|unborn)
      if [ ! -f "$1" ] || [ -L "$1" ]; then
        RP_STATUS=nonregular
        return 0
      fi
      ;;
    tracked)
      if [ -L "$1" ] || { [ -e "$1" ] && [ ! -f "$1" ]; }; then
        RP_STATUS=nonregular
        return 0
      fi
      ;;
  esac
  if is_binary_path "$1"; then
    RP_STATUS=binary
    return 0
  fi
  if is_included "$1"; then
    RP_STATUS=included
  fi
}

emit_rule_file() {
  f=$1
  if [ ! -e "$f" ] && [ ! -L "$f" ]; then
    return 0
  fi
  classify_path "$f" artifact
  case "$RP_STATUS" in
    restricted)
      printf '[SKIPPED: %s — sensitive/restricted path]\n' "$f"
      return 0
      ;;
    nonregular)
      printf '[SKIPPED: %s — missing or non-regular file]\n' "$f"
      return 0
      ;;
    binary)
      printf '[SKIPPED: %s — binary file]\n' "$f"
      return 0
      ;;
    included)
      printf '[INCLUDED BY REQUEST: %s — restricted path included explicitly]\n' "$f"
      ;;
  esac
  printf '=== %s ===\n' "$f"
  cat "$f" || die "cannot read $f"
  printf '\n'
}

if git rev-parse --verify --quiet HEAD >/dev/null 2>&1; then
  HAS_HEAD=1
  BASE=$(git rev-parse HEAD 2>/dev/null) || die "cannot resolve HEAD"
  BASE_LABEL=$BASE
  TRACKED_KIND=tracked
  TRACKED=$(git --literal-pathspecs -c core.quotepath=false diff --no-renames --name-only HEAD -- .) || die "git diff --name-only failed"
else
  REV_RC=$?
  [ "$REV_RC" -eq 1 ] || die "cannot resolve HEAD"
  # Distinguish an unborn branch from a Git error.
  git symbolic-ref -q HEAD >/dev/null 2>&1 || die "cannot resolve HEAD"
  COMMIT_COUNT=$(git rev-list --all --count 2>/dev/null) || die "cannot inspect repository history"
  [ "$COMMIT_COUNT" = "0" ] || die "cannot resolve HEAD"
  HAS_HEAD=0
  BASE=""
  BASE_LABEL="unborn"
  TRACKED_KIND=unborn
  TRACKED=$(git -c core.quotepath=false ls-files) || die "git ls-files failed"
fi

UNTRACKED=$(git -c core.quotepath=false ls-files --others --exclude-standard) || die "git ls-files --others failed"

printf '=== REVIEW PACK ===\n'
printf 'Base revision: %s\n\n' "$BASE_LABEL"

printf '=== COVERAGE GAPS ===\n'
GAP_COUNT=0
NOTE_COUNT=0
if [ -n "$TRACKED" ]; then
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    classify_path "$f" "$TRACKED_KIND"
    case "$RP_STATUS" in
      restricted)
        printf 'tracked: %s — sensitive/restricted path (skipped; use --include to override)\n' "$f"
        GAP_COUNT=$((GAP_COUNT + 1))
        ;;
      nonregular)
        printf 'tracked: %s — missing or non-regular file (content skipped)\n' "$f"
        GAP_COUNT=$((GAP_COUNT + 1))
        ;;
      binary)
        printf 'tracked: %s — binary file (content skipped)\n' "$f"
        GAP_COUNT=$((GAP_COUNT + 1))
        ;;
      included)
        printf 'tracked: %s — restricted path included by explicit --include\n' "$f"
        NOTE_COUNT=$((NOTE_COUNT + 1))
        ;;
    esac
  done <<EOF
$TRACKED
EOF
fi
if [ -n "$UNTRACKED" ]; then
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    classify_path "$f" untracked
    case "$RP_STATUS" in
      restricted)
        printf 'untracked: %s — sensitive/restricted path (skipped; use --include to override)\n' "$f"
        GAP_COUNT=$((GAP_COUNT + 1))
        ;;
      nonregular)
        printf 'untracked: %s — missing or non-regular file (content skipped)\n' "$f"
        GAP_COUNT=$((GAP_COUNT + 1))
        ;;
      binary)
        printf 'untracked: %s — binary file (content skipped)\n' "$f"
        GAP_COUNT=$((GAP_COUNT + 1))
        ;;
      included)
        printf 'untracked: %s — restricted path included by explicit --include\n' "$f"
        NOTE_COUNT=$((NOTE_COUNT + 1))
        ;;
    esac
  done <<EOF
$UNTRACKED
EOF
fi
if [ "$GAP_COUNT" -eq 0 ] && [ "$NOTE_COUNT" -eq 0 ]; then
  printf '(no skipped content)\n'
fi
printf '\n'

printf '=== CHANGED FILES ===\n'
if [ -n "$TRACKED" ]; then
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    classify_path "$f" "$TRACKED_KIND"
    case "$RP_STATUS" in
      restricted) printf 'tracked: %s [content skipped: sensitive/restricted path]\n' "$f" ;;
      nonregular) printf 'tracked: %s [content skipped: missing or non-regular file]\n' "$f" ;;
      binary) printf 'tracked: %s [content skipped: binary file]\n' "$f" ;;
      included) printf 'tracked: %s [restricted path included by --include]\n' "$f" ;;
      *) printf 'tracked: %s\n' "$f" ;;
    esac
  done <<EOF
$TRACKED
EOF
else
  printf '(no tracked changes)\n'
fi
if [ -n "$UNTRACKED" ]; then
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    classify_path "$f" untracked
    case "$RP_STATUS" in
      restricted) printf 'untracked: %s [content skipped: sensitive/restricted path]\n' "$f" ;;
      nonregular) printf 'untracked: %s [content skipped: missing or non-regular file]\n' "$f" ;;
      binary) printf 'untracked: %s [content skipped: binary file]\n' "$f" ;;
      included) printf 'untracked: %s [restricted path included by --include]\n' "$f" ;;
      *) printf 'untracked: %s\n' "$f" ;;
    esac
  done <<EOF
$UNTRACKED
EOF
else
  printf '(no untracked files)\n'
fi
printf '\n'

HAS_BACKEND=0
HAS_FRONTEND=0
HAS_DOMAIN=0

collect_flags() {
  f=$1
  kind=$2
  classify_path "$f" "$kind"
  case "$RP_STATUS" in
    restricted|nonregular|binary) return 0 ;;
  esac
  case "$f" in
    backend/*)
      HAS_BACKEND=1
      HAS_DOMAIN=1
      ;;
    frontend/*)
      HAS_FRONTEND=1
      HAS_DOMAIN=1
      ;;
    openspec/*|rules/domain.md|rules/product-principles.md)
      HAS_DOMAIN=1
      ;;
  esac
}

if [ -n "$TRACKED" ]; then
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    collect_flags "$f" "$TRACKED_KIND"
  done <<EOF
$TRACKED
EOF
fi
if [ -n "$UNTRACKED" ]; then
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    collect_flags "$f" untracked
  done <<EOF
$UNTRACKED
EOF
fi

if [ "$WITH_PRINCIPLES" -eq 1 ]; then
  emit_rule_file rules/product-principles.md
fi

if [ "$DOMAIN_MODE" = yes ] || { [ "$DOMAIN_MODE" = auto ] && [ "$HAS_DOMAIN" -eq 1 ]; }; then
  emit_rule_file rules/domain.md
fi

if [ "$HAS_BACKEND" -eq 1 ]; then
  for f in backend/AGENTS.md rules/architecture.md rules/go.md rules/api-contract.md rules/testing.md; do
    emit_rule_file "$f"
  done
fi

if [ "$HAS_FRONTEND" -eq 1 ]; then
  for f in frontend/AGENTS.md rules/frontend.md rules/non-technical-ux.md; do
    emit_rule_file "$f"
  done
fi

emit_change_file() {
  f=$1
  classify_path "$f" artifact
  case "$RP_STATUS" in
    restricted)
      printf '\n[SKIPPED: %s — sensitive/restricted path]\n' "$f"
      return 0
      ;;
    nonregular)
      printf '\n[SKIPPED: %s — missing or non-regular file]\n' "$f"
      return 0
      ;;
    binary)
      printf '\n[SKIPPED: %s — binary file]\n' "$f"
      return 0
      ;;
    included)
      printf '\n[INCLUDED BY REQUEST: %s — restricted path included explicitly]\n' "$f"
      ;;
  esac
  printf '\n--- %s ---\n' "$f"
  cat "$f" || die "cannot read $f"
}

if [ -n "$CHANGE" ]; then
  printf '=== OpenSpec change: %s ===\n' "$CHANGE"
  for name in proposal.md design.md tasks.md; do
    f="openspec/changes/$CHANGE/$name"
    if [ ! -e "$f" ] && [ ! -L "$f" ]; then
      continue
    fi
    emit_change_file "$f"
  done
  if [ -d "openspec/changes/$CHANGE/specs" ]; then
    TMP_SPECS=$(mktemp "${TMPDIR:-/tmp}/review-pack-specs.XXXXXX") || die "mktemp failed"
    find "openspec/changes/$CHANGE/specs" -type f -name '*.md' > "$TMP_SPECS" || die "find specs failed"
    LC_ALL=C sort -o "$TMP_SPECS" "$TMP_SPECS" || die "sort specs failed"
    while IFS= read -r f; do
      [ -n "$f" ] || continue
      emit_change_file "$f"
    done < "$TMP_SPECS"
    rm -f "$TMP_SPECS"
    TMP_SPECS=""
  fi
  printf '\n'
fi

printf '=== TRACKED DIFF (HEAD -> working tree) ===\n'
if [ -z "$TRACKED" ]; then
  printf '(no tracked changes)\n'
else
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    classify_path "$f" "$TRACKED_KIND"
    case "$RP_STATUS" in
      restricted)
        printf '\n[SKIPPED: %s — sensitive/restricted path]\n' "$f"
        continue
        ;;
      nonregular)
        printf '\n[SKIPPED: %s — missing or non-regular file]\n' "$f"
        continue
        ;;
      binary)
        printf '\n[SKIPPED: %s — binary file; attach separately only if in scope and safe]\n' "$f"
        continue
        ;;
      included)
        printf '\n[INCLUDED BY REQUEST: %s — restricted path included explicitly]\n' "$f"
        ;;
    esac
    printf '\n--- tracked diff: %s ---\n' "$f"
    if [ "$HAS_HEAD" -eq 1 ]; then
      git --literal-pathspecs -c core.quotepath=false diff --no-ext-diff --no-textconv --no-color --no-renames HEAD -- "$f" || die "git diff failed for $f"
    else
      if [ -f "$f" ] && [ ! -L "$f" ]; then
        rc=0
        git --literal-pathspecs -c core.quotepath=false diff --no-ext-diff --no-textconv --no-color --no-index -- /dev/null "$f" || rc=$?
        [ "$rc" -le 1 ] || die "git diff --no-index failed for $f (exit $rc)"
      else
        printf '[SKIPPED: %s — file missing or non-regular in working tree]\n' "$f"
      fi
    fi
  done <<EOF
$TRACKED
EOF
fi
printf '\n'

printf '=== UNTRACKED FILES ===\n'
if [ -z "$UNTRACKED" ]; then
  printf '(none)\n'
else
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    classify_path "$f" untracked
    case "$RP_STATUS" in
      restricted)
        printf '\n[SKIPPED: %s — sensitive/restricted path]\n' "$f"
        continue
        ;;
      nonregular)
        printf '\n[SKIPPED: %s — missing or non-regular file]\n' "$f"
        continue
        ;;
      binary)
        printf '\n[SKIPPED: %s — binary file; attach separately only if in scope and safe]\n' "$f"
        continue
        ;;
      included)
        printf '\n[INCLUDED BY REQUEST: %s — restricted path included explicitly]\n' "$f"
        ;;
    esac
    printf '\n--- new file: %s ---\n' "$f"
    rc=0
    git --literal-pathspecs -c core.quotepath=false diff --no-ext-diff --no-textconv --no-color --no-index -- /dev/null "$f" || rc=$?
    [ "$rc" -le 1 ] || die "git diff --no-index failed for $f (exit $rc)"
  done <<EOF
$UNTRACKED
EOF
fi

printf '\n=== END REVIEW PACK ===\n'
