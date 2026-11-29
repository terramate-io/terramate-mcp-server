#!/usr/bin/env bash
#
# Vendors the Terramate agent skill from terramate-io/agent-skills at a pinned tag
# into skills/, where it is embedded into the server binary and served over MCP.
#
# Usage:
#   scripts/sync-skills.sh <tag>            replace skills/ with the content of the tag
#   scripts/sync-skills.sh --check <tag>    compare skills/ with the tag, change nothing
#
# Example: scripts/sync-skills.sh v1.2.1
#
# Only the skill's SKILL.md and rules/*.md are copied. AGENTS.md is a generated
# concatenation of the rules and is left out on purpose. The script fails when
# the skill contains anything else, so that no file is dropped unnoticed.
#
# The new content is prepared in a temporary directory first. In sync mode it
# replaces the old content only when every check has passed, so a failed run
# leaves skills/ as it was. In check mode skills/ is never written to.

set -euo pipefail

REPO="terramate-io/agent-skills"
SKILL="terramate-best-practices"

mode="sync"
if [[ "${1:-}" == "--check" ]]; then
  mode="check"
  shift
fi
TAG="${1:?usage: scripts/sync-skills.sh [--check] <tag>}"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
dest="${root}/skills/${SKILL}"
source_file="${root}/skills/SOURCE"
tmp="$(mktemp -d)"
sibling="${root}/skills/.${SKILL}.staged"
trap 'rm -rf "${tmp}" "${sibling}"' EXIT

curl --fail --silent --show-error --location \
  "https://codeload.github.com/${REPO}/tar.gz/refs/tags/${TAG}" \
  --output "${tmp}/src.tar.gz"
mkdir "${tmp}/src"
tar -xzf "${tmp}/src.tar.gz" -C "${tmp}/src" --strip-components=1

src="${tmp}/src/skills/${SKILL}"
if [[ ! -f "${src}/SKILL.md" || ! -d "${src}/rules" ]]; then
  echo "error: ${SKILL} not found in ${REPO}@${TAG}" >&2
  exit 1
fi

# Everything in the skill directory must be accounted for: SKILL.md, the
# generated AGENTS.md, and rule files that go:embed includes. go:embed skips
# files whose names start with "." or "_".
unexpected="$(cd "${src}" && find . -mindepth 1 \
  ! -path ./SKILL.md ! -path ./AGENTS.md ! -path ./rules \
  ! \( -path './rules/*.md' ! -name '.*' ! -name '_*' ! -path './rules/*/*' \) -print)"
if [[ -n "${unexpected}" ]]; then
  echo "error: ${SKILL}@${TAG} contains files this script does not vendor:" >&2
  echo "${unexpected}" >&2
  echo "Extend scripts/sync-skills.sh and the skills package before updating." >&2
  exit 1
fi

rules=("${src}"/rules/*.md)
if [[ ! -f "${rules[0]}" ]]; then
  echo "error: ${SKILL}@${TAG} has no rule files" >&2
  exit 1
fi

# The commit the tag points at. For an annotated tag the peeled entry (^{}) is the commit.
commit="$(git ls-remote "https://github.com/${REPO}" "refs/tags/${TAG}^{}" "refs/tags/${TAG}" \
  | sort -k2 -r | head -n 1 | cut -f1)"
if [[ -z "${commit}" ]]; then
  echo "error: could not resolve the commit of ${REPO}@${TAG}" >&2
  exit 1
fi

stage="${tmp}/stage"
mkdir -p "${stage}/rules"
cp "${src}/SKILL.md" "${stage}/SKILL.md"
cp "${rules[@]}" "${stage}/rules/"

cat > "${tmp}/SOURCE" <<META
repository: https://github.com/${REPO}
tag: ${TAG}
commit: ${commit}
skill: ${SKILL}
license: MIT
META

if [[ "${mode}" == "check" ]]; then
  failed=0
  if ! diff -r "${stage}" "${dest}"; then
    echo "error: skills/${SKILL} differs from ${REPO}@${TAG}" >&2
    failed=1
  fi
  if ! diff "${tmp}/SOURCE" "${source_file}"; then
    echo "error: skills/SOURCE does not describe ${REPO}@${TAG}" >&2
    failed=1
  fi
  if [[ "${failed}" -ne 0 ]]; then
    echo "Run 'make skills/sync' and commit the result." >&2
    exit 1
  fi
  echo "skills/${SKILL} matches ${REPO}@${TAG} (${commit:0:12})"
  exit 0
fi

# Sync: copy next to the destination first, then swap, so that the destination
# is never left half written.
rm -rf "${sibling}"
cp -R "${stage}" "${sibling}"
rm -rf "${dest}"
mv "${sibling}" "${dest}"
cp "${tmp}/SOURCE" "${source_file}"

count="$(find "${dest}" -type f | wc -l | tr -d ' ')"
echo "Vendored ${SKILL} from ${REPO}@${TAG} (${commit:0:12}): ${count} files"
