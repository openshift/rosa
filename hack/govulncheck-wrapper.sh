#!/usr/bin/env bash
# Copyright Red Hat
# SPDX-License-Identifier: Apache-2.0


# govulncheck-wrapper.sh - Run govulncheck while ignoring specified vulnerabilities.
#
# Adapted from openshift/ci-chat-bot hack/govulncheck-wrapper.sh with source/binary
# mode support and optional yq-less YAML parsing for CI environments.
#
# Usage:
#   ./hack/govulncheck-wrapper.sh --mode source [govulncheck patterns...]
#   ./hack/govulncheck-wrapper.sh --mode binary <path-to-binary>
#
# Configuration file format (YAML):
#   ignored_vulnerabilities:
#     - id: GO-2024-12345
#       module: github.com/example/module
#       reason: "No fix available - ..."

set -euo pipefail

print_usage() {
	cat <<'EOF'
Usage: govulncheck-wrapper.sh --mode <source|binary> [target...]

Options:
  --mode MODE       Scan mode: source (reachable dependency CVEs) or binary (stdlib/toolchain CVEs)
  --config FILE     Path to YAML config file (default: .govulncheck-ignore.yaml)
  --verbose         Enable verbose output
  -h, --help        Show this help message

Environment:
  GOVULNCHECK_BIN   Path to the govulncheck binary (default: govulncheck on PATH)

Requires jq to parse govulncheck JSON output. yq is optional; an awk fallback parses
the ignore file when yq is not installed.
EOF
}

CONFIG_FILE=".govulncheck-ignore.yaml"
MODE=""
VERBOSE=0
GOVULNCHECK_BIN="${GOVULNCHECK_BIN:-govulncheck}"
TARGETS=()

while [[ $# -gt 0 ]]; do
	case "$1" in
	--mode)
		MODE="$2"
		shift 2
		;;
	--config)
		CONFIG_FILE="$2"
		shift 2
		;;
	--verbose)
		VERBOSE=1
		shift
		;;
	-h | --help)
		print_usage
		exit 0
		;;
	*)
		TARGETS+=("$1")
		shift
		;;
	esac
done

log_info() {
	echo "[INFO] $*"
}

log_error() {
	echo "[ERROR] $*" >&2
}

if [[ -z "$MODE" ]]; then
	log_error "--mode is required"
	print_usage
	exit 1
fi

if [[ "$MODE" != "source" && "$MODE" != "binary" ]]; then
	log_error "unsupported mode: $MODE"
	exit 1
fi

if [[ ${#TARGETS[@]} -eq 0 ]]; then
	if [[ "$MODE" == "source" ]]; then
		TARGETS=("./...")
	else
		log_error "binary mode requires a path to the compiled binary"
		exit 1
	fi
fi

if [[ "$MODE" == "binary" && ${#TARGETS[@]} -ne 1 ]]; then
	log_error "binary mode supports exactly one binary path"
	exit 1
fi

if [[ ! -x "$GOVULNCHECK_BIN" ]] && ! command -v "$GOVULNCHECK_BIN" >/dev/null; then
	log_error "govulncheck not found: $GOVULNCHECK_BIN"
	exit 1
fi

if [[ ! -f "$CONFIG_FILE" ]]; then
	log_error "config file not found: $CONFIG_FILE"
	exit 1
fi

if ! command -v jq >/dev/null; then
	log_error "jq not found"
	exit 1
fi

# Emits one "id|module|mode" record per ignore entry. An entry without a mode
# key applies to both scans and is emitted with the "any" sentinel.
#
# The awk fallback is not a YAML parser. It is the parser CI actually uses,
# because the presubmit image installs jq but not yq, so it refuses anything
# outside the simple block style this file uses rather than guessing. Guessing
# is unsafe in one specific direction: an unseen "mode" key defaults to the
# widest value, which would silently re-widen a scan-scoped exception.
load_raw_ignored_list() {
	local yq_output yq_stderr
	if command -v yq >/dev/null 2>&1; then
		yq_stderr=$(mktemp)
		# shellcheck disable=SC2064
		trap "rm -f '$yq_stderr'" RETURN

		# Concatenation rather than string interpolation around the
		# alternative operator: mikefarah yq rejects "\(.mode // "any")".
		# ".module // """ keeps an entry missing module visible as an
		# empty field instead of making mikefarah yq drop the record.
		if yq_output=$(yq -r '.ignored_vulnerabilities[]? | .id + "|" + (.module // "") + "|" + (.mode // "any")' "$CONFIG_FILE" 2>"$yq_stderr"); then
			if [[ -n "$yq_output" ]]; then
				printf '%s\n' "$yq_output"
			fi
			return 0
		fi
		# Diagnostics go to stderr: this function's stdout is the parsed
		# record stream, so a log line there would be read back as data.
		log_info "yq failed to parse $CONFIG_FILE; falling back to awk: $(tr '\n' ' ' <"$yq_stderr")" >&2
	else
		log_info "yq not found; parsing $CONFIG_FILE with awk fallback" >&2
	fi

	# Keys may appear in any order, so a record is flushed at the next entry
	# boundary ("- id:") or at EOF, never at a fixed key.
	awk '
		function fail(message) {
			printf("%s (line %d): %s\n", FILENAME, FNR, message) > "/dev/stderr"
			failed = 1
			exit 1
		}
		function trim(value) {
			sub(/\r$/, "", value)
			gsub(/^[ \t]+|[ \t]+$/, "", value)
			gsub(/^"|"$/, "", value)
			gsub(/^\x27|\x27$/, "", value)
			return value
		}
		function flush() {
			if (id != "") {
				print id "|" module "|" (mode == "" ? "any" : mode)
			}
			id = ""
			module = ""
			mode = ""
		}
		/^ignored_vulnerabilities[ \t]*:/ { in_entries = 1; next }
		# A non-indented, non-comment line ends the block.
		in_entries && /^[^ \t#]/ { flush(); in_entries = 0; next }
		!in_entries { next }
		/^[ \t]*#/ { next }
		/^[ \t]*$/ { next }
		# A block scalar would continue over lines this parser cannot
		# attribute to a key, so refuse rather than mis-attribute them.
		/^[ \t]*-?[ \t]*[A-Za-z_][A-Za-z0-9_-]*[ \t]*:[ \t]*[|>]/ {
			fail("block scalars are not supported by the awk fallback; install yq")
		}
		/^[ \t]*-[ \t]*id[ \t]*:/ {
			flush()
			sub(/^[ \t]*-[ \t]*id[ \t]*:[ \t]*/, "")
			id = trim($0)
			if (id == "") {
				fail("entry has an empty id")
			}
			next
		}
		/^[ \t]*module[ \t]*:/ {
			sub(/^[ \t]*module[ \t]*:[ \t]*/, "")
			module = trim($0)
			next
		}
		/^[ \t]*mode[ \t]*:/ {
			sub(/^[ \t]*mode[ \t]*:[ \t]*/, "")
			mode = trim($0)
			next
		}
		/^[ \t]*reason[ \t]*:/ { next }
		# Anything else inside the block is a key this parser does not
		# model. Skipping it could drop a "mode" variant and silently
		# widen an exception, so stop instead.
		{
			fail("unsupported line for the awk fallback; install yq")
		}
		END {
			if (!failed) {
				flush()
			}
		}
	' "$CONFIG_FILE"
}

# Populates IGNORED_ENTRIES with validated "id|module|mode" records. Validation
# runs once at startup rather than lazily, so a malformed ignore file fails even
# when a scan reports no findings.
IGNORED_ENTRIES=()
init_ignored_entries() {
	local entry entry_id entry_module entry_mode raw
	local -a records=()

	# A temp file rather than process substitution: the latter discards the
	# producer's exit status, so a parse failure would look like an empty
	# ignore list.
	raw=$(mktemp)
	# shellcheck disable=SC2064
	trap "rm -f '$raw'" RETURN

	if ! load_raw_ignored_list >"$raw"; then
		log_error "failed to parse $CONFIG_FILE"
		return 1
	fi

	while IFS= read -r entry; do
		[[ -z "$entry" ]] && continue

		entry_id="${entry%%|*}"
		entry_mode="${entry##*|}"
		entry_module="${entry#*|}"
		entry_module="${entry_module%|*}"

		if [[ -z "$entry_id" || -z "$entry_module" ]]; then
			log_error "entry '${entry}' in $CONFIG_FILE is missing an id or module"
			return 1
		fi

		case "$entry_mode" in
		any | source | binary) ;;
		*)
			log_error "invalid mode '${entry_mode}' for ${entry_id} in $CONFIG_FILE (expected source, binary, or no mode)"
			return 1
			;;
		esac

		records+=("$entry")
	done <"$raw"

	IGNORED_ENTRIES=()
	if [[ ${#records[@]} -gt 0 ]]; then
		IGNORED_ENTRIES=("${records[@]}")
	fi

	return 0
}

# Emits "id|module" for the entries that apply to the current scan mode, so an
# entry scoped to the other scan neither suppresses a finding nor is treated as
# stale there.
load_ignored_list() {
	local entry entry_mode
	local -a applicable=()

	for entry in ${IGNORED_ENTRIES+"${IGNORED_ENTRIES[@]}"}; do
		entry_mode="${entry##*|}"
		if [[ "$entry_mode" == "any" || "$entry_mode" == "$MODE" ]]; then
			applicable+=("${entry%|*}")
		fi
	done

	if [[ ${#applicable[@]} -gt 0 ]]; then
		printf '%s\n' "${applicable[@]}"
	fi
}

run_govulncheck() {
	local -a cmd=("$GOVULNCHECK_BIN" -json)
	if [[ "$MODE" == "binary" ]]; then
		cmd+=(-mode binary)
	fi
	cmd+=("${TARGETS[@]}")

	# This function's stdout is captured as the govulncheck JSON, so the
	# diagnostic goes to stderr to keep that payload parseable.
	[[ $VERBOSE -eq 1 ]] && log_info "Running: ${cmd[*]}" >&2

	local stdout_file stderr_file
	stdout_file=$(mktemp)
	stderr_file=$(mktemp)
	# shellcheck disable=SC2064
	trap 'rm -f "$stdout_file" "$stderr_file"' RETURN

	set +e
	"${cmd[@]}" >"$stdout_file" 2>"$stderr_file"
	local exit_code=$?
	set -e

	if [[ -s "$stderr_file" ]]; then
		cat "$stderr_file" >&2
	fi

	local output
	output=$(<"$stdout_file")

	if [[ $exit_code -ne 0 ]]; then
		log_error "govulncheck failed (exit $exit_code)"
		[[ -n "$output" ]] && echo "$output" >&2
		return 1
	fi

	if grep -qE '^govulncheck:' <<<"$output"; then
		log_error "govulncheck reported errors"
		echo "$output" >&2
		return 1
	fi

	if [[ -n "$output" ]]; then
		if ! jq_stderr=$(echo "$output" | jq -e -n 'inputs' 2>&1 >/dev/null); then
			log_error "govulncheck output is not valid JSON"
			log_error "$jq_stderr"
			echo "$output" >&2
			return 1
		fi
	fi

	printf '%s' "$output"
}

extract_findings() {
	local vuln_json="$1"
	local jq_filter

	if [[ "$MODE" == "source" ]]; then
		jq_filter='select(.finding) | select(.finding.trace | length > 1) | {id: .finding.osv, module: .finding.trace[0].module, fixed: .finding.fixed_version}'
	else
		jq_filter='select(.finding) | {id: .finding.osv, module: (.finding.trace[0].module // "stdlib"), fixed: .finding.fixed_version}'
	fi

	echo "$vuln_json" | jq -c "$jq_filter"
}

warn_stale_ignore_entries() {
	local matched_ignored="$1"
	local scan_label="$2"

	[[ $VERBOSE -eq 1 ]] || return 0

	local ignored_list entry
	ignored_list=$(load_ignored_list)

	while IFS= read -r entry; do
		[[ -z "$entry" ]] && continue
		if ! grep -qxF "$entry" <<<"$matched_ignored"; then
			log_info "$scan_label: stale ignore entry ${entry%%|*} in ${entry#*|} (not reported by govulncheck)"
		fi
	done <<<"$ignored_list"
}

evaluate_findings() {
	local findings="$1"
	local scan_label="$2"

	if [[ -z "$findings" ]]; then
		log_info "$scan_label: no vulnerabilities found"
		warn_stale_ignore_entries "" "$scan_label"
		return 0
	fi

	local unique_vulns
	unique_vulns=$(echo "$findings" | jq -c -s 'unique_by(.id + .module)' | jq -c '.[]')

	local ignored_list
	ignored_list=$(load_ignored_list)

	local ignored_count=0
	local unignored_count=0
	local unignored_vulns=""
	local matched_ignored=""

	while IFS= read -r vuln; do
		[[ -z "$vuln" ]] && continue

		local vuln_id module fixed
		vuln_id=$(echo "$vuln" | jq -r '.id')
		module=$(echo "$vuln" | jq -r '.module')
		fixed=$(echo "$vuln" | jq -r '.fixed // "N/A"')

		if grep -qxF "${vuln_id}|${module}" <<<"$ignored_list"; then
			((ignored_count++)) || true
			matched_ignored="${matched_ignored}${vuln_id}|${module}"$'\n'
			[[ $VERBOSE -eq 1 ]] && log_info "$scan_label: ignored $vuln_id in $module (listed in $CONFIG_FILE)"
		else
			((unignored_count++)) || true
			unignored_vulns="${unignored_vulns} - $vuln_id in $module (fixed: $fixed)\n"
			[[ $VERBOSE -eq 1 ]] && log_error "$scan_label: found $vuln_id in $module (fixed: $fixed)"
		fi
	done <<<"$unique_vulns"

	log_info "$scan_label: $unignored_count unignored, $ignored_count ignored"
	warn_stale_ignore_entries "$matched_ignored" "$scan_label"

	if [[ $unignored_count -gt 0 ]]; then
		log_error "$scan_label: unignored vulnerabilities found:"
		echo -e "$unignored_vulns" >&2
		return 1
	fi

	return 0
}

[[ $VERBOSE -eq 1 ]] && log_info "Using config file: $CONFIG_FILE"

# Validate the ignore file before scanning: a malformed entry must fail the run
# even when the scan happens to report nothing.
init_ignored_entries

vuln_json=$(run_govulncheck)
findings=$(extract_findings "$vuln_json")
scan_label="govulncheck ($MODE)"
evaluate_findings "$findings" "$scan_label"
