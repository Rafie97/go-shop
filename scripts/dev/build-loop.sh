#!/usr/bin/env bash
# Build tasks with a cheap coding agent and review them with Claude.
# Maintainer tooling only: the shop never runs this.
#
#   scripts/dev/build-loop.sh "Step 7 in docs/plans/README.md" ["next task" ...]
#
# For each task:
#   1. Cline (the builder, using its configured model) does the task and commits.
#   2. The checks run: scripts/test.sh, race, then browser, fuzz and images.
#      A failure goes back to the builder with the logs.
#   3. A fresh Claude session reviews the task's commits, read-only.
#   4. Findings go back to the builder; then checks and review run again.
# The loop stops at the first task it cannot finish. It never pushes or merges.
# Logs and reviews go to .git/build-loop/<run>/, which git never commits.
#
# Settings (environment variables):
#   BUILDER_ARGS       extra Cline options, e.g. "-m deepseek/deepseek-v4.1-flash-1214"
#   BUILDER_THINKING   Cline reasoning effort (default high)
#   BUILD_TIMEOUT      seconds for one builder run (default 3600)
#   REVIEW_MODEL       Claude model for reviews (default opus)
#   REVIEW_EFFORT      Claude effort for reviews (default high)
#   REVIEW_TIMEOUT     seconds for one review (default 1800)
#   MAX_FIX_TRIES      builder attempts to get the checks passing (default 3)
#   MAX_REVIEW_ROUNDS  review rounds before asking a person (default 2)
#   GATES              check waves, "|" between waves (default "all race | browser fuzz images")
set -euo pipefail
cd "$(dirname "$0")/../.."

BUILDER_THINKING="${BUILDER_THINKING:-high}"
BUILD_TIMEOUT="${BUILD_TIMEOUT:-3600}"
REVIEW_MODEL="${REVIEW_MODEL:-opus}"
REVIEW_EFFORT="${REVIEW_EFFORT:-high}"
REVIEW_TIMEOUT="${REVIEW_TIMEOUT:-1800}"
MAX_FIX_TRIES="${MAX_FIX_TRIES:-3}"
MAX_REVIEW_ROUNDS="${MAX_REVIEW_ROUNDS:-2}"
GATES="${GATES:-all race | browser fuzz images}"

if [ $# -eq 0 ]; then
	sed -n '2,25p' "$0" | sed 's/^# \{0,1\}//'
	exit 2
fi

# The claude command, or the one inside the VS Code extension.
CLAUDE="$(command -v claude || true)"
if [ -z "$CLAUDE" ]; then
	CLAUDE="$(ls -d "${USERPROFILE:-$HOME}"/.vscode/extensions/anthropic.claude-code-*/resources/native-binary/claude* 2>/dev/null | sort -V | tail -n1 || true)"
fi
command -v cline >/dev/null || { echo "cline is not installed" >&2; exit 1; }
[ -n "$CLAUDE" ] || { echo "claude is not installed" >&2; exit 1; }

branch="$(git rev-parse --abbrev-ref HEAD)"
case "$branch" in
main | master | HEAD) echo "Run this on a work branch, not $branch" >&2; exit 1 ;;
esac
if [ -n "$(git status --porcelain)" ]; then
	echo "The working tree has uncommitted changes; commit or stash them first" >&2
	exit 1
fi

# Windows programs (Cline, Claude) need C:/ paths inside their prompts.
root="$(pwd -W 2>/dev/null || pwd)"
run="$root/.git/build-loop/$(date +%Y%m%d-%H%M%S)"
mkdir -p "$run"
summary="$run/summary.md"
say() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*" | tee -a "$summary"; }

# --- the builder -------------------------------------------------------------

rules="Read CLAUDE.md and docs/plans/README.md, and follow \"Rules for an unattended run\" in the README. Work on the current branch, $branch. Never create a branch, push, merge or edit scripts/dev/. Write tests first, as docs/plans/11-tests.md says. Before you commit, run scripts/test.sh and fix whatever it reports; the other checks run after you finish. Commit all your work with a clear message and leave the working tree clean."

# build <log> <prompt>: one fresh builder run. It succeeds when it made at
# least one commit and left nothing uncommitted.
build() {
	local log="$1" prompt="$2" before
	before="$(git rev-parse HEAD)"
	# shellcheck disable=SC2086
	timeout $((BUILD_TIMEOUT + 120)) cline --thinking "$BUILDER_THINKING" -t "$BUILD_TIMEOUT" \
		${BUILDER_ARGS:-} "$prompt" </dev/null >"$log" 2>&1 || true
	if [ -n "$(git status --porcelain)" ]; then
		say "    the builder left uncommitted changes (log: $log)"
		return 1
	fi
	if [ "$(git rev-parse HEAD)" = "$before" ]; then
		say "    the builder made no commit (log: $log)"
		return 1
	fi
	say "    builder committed: $(git log --format=%s -1)"
}

# --- the checks --------------------------------------------------------------

# gates <dir>: runs each wave's checks at once; stops at the first failing
# wave and lists the failed logs in <dir>/failed.
gates() {
	local dir="$1" wave g i failed=0
	local -a waves pids names
	IFS='|' read -ra waves <<<"$GATES"
	for wave in "${waves[@]}"; do
		pids=() names=()
		for g in $wave; do
			bash scripts/test.sh "$g" >"$dir/check-$g.log" 2>&1 &
			pids+=($!) names+=("$g")
		done
		for i in "${!pids[@]}"; do
			if wait "${pids[$i]}"; then
				say "    ${names[$i]}: passed"
			else
				say "    ${names[$i]}: FAILED ($dir/check-${names[$i]}.log)"
				echo "$dir/check-${names[$i]}.log" >>"$dir/failed"
				failed=1
			fi
		done
		[ "$failed" = 0 ] || return 1
	done
}

# build_and_check <dir> <prompt>: builder run, then checks; failures go back
# to the builder up to MAX_FIX_TRIES times.
build_and_check() {
	local dir="$1" task_prompt="$2" prompt="$2" try
	mkdir -p "$dir"
	for try in $(seq 1 "$MAX_FIX_TRIES"); do
		say "  builder, attempt $try"
		if build "$dir/builder-$try.log" "$prompt"; then
			mkdir -p "$dir/checks-$try"
			if gates "$dir/checks-$try"; then
				return 0
			fi
			prompt="$rules These checks failed after your last commit; the logs are: $(tr '\n' ' ' <"$dir/checks-$try/failed"). Find the cause and fix it, never by weakening, skipping or deleting a test or by raising a time limit. Then commit."
		else
			prompt="$task_prompt Your previous attempt did not end with a commit and a clean working tree; finish it."
		fi
	done
	return 1
}

# --- the reviewer ------------------------------------------------------------

# review <out> <range> <task> [<previous review>]: a fresh, read-only Claude
# session. Prints PASS or FINDINGS.
review() {
	local out="$1" range="$2" task="$3" previous="${4:-}" prompt json verdict
	prompt="Another coding agent committed work on this branch for the task below. Review only the changes in \`git diff $range\`; use git log, git show and git diff, and read files as you need.

Task: $task

Report only problems worth fixing before this merges: bugs, security holes (strangers share the store's network), mistakes with money, orders or permissions, broken rules from CLAUDE.md, and tests the task or plan asks for that are missing or do not prove the behaviour. Skip style. Check each finding against the code before you report it."
	if [ -n "$previous" ]; then
		prompt="$prompt

An earlier review is in $previous. Check that each of its findings is fixed, and review the new changes."
	fi
	prompt="$prompt

Answer in exactly this form and nothing else:
VERDICT: PASS
or
VERDICT: FINDINGS
1. <file>:<line>: <problem>. Failure: <what goes wrong>. Fix: <what to change>."
	json="$out.json"
	timeout "$REVIEW_TIMEOUT" "$CLAUDE" -p "$prompt" --model "$REVIEW_MODEL" --effort "$REVIEW_EFFORT" \
		--output-format json --no-session-persistence --strict-mcp-config \
		--allowedTools Read Grep Glob "Bash(git diff:*)" "Bash(git log:*)" "Bash(git show:*)" \
		</dev/null >"$json" 2>"$out.err" || true
	node -e '
		const fs = require("fs");
		let r = {};
		try { r = JSON.parse(fs.readFileSync(process.argv[1], "utf8")); } catch { }
		fs.writeFileSync(process.argv[2], (r.result || "VERDICT: ERROR (see " + process.argv[1] + ")") + "\n");
		const cost = typeof r.total_cost_usd === "number" ? r.total_cost_usd.toFixed(2) : "?";
		fs.appendFileSync(process.argv[3], `    review cost about $${cost} (API price), ${Math.round((r.duration_ms || 0) / 1000)}s\n`);
	' "$json" "$out" "$summary"
	verdict="$(grep -m1 -o 'VERDICT: [A-Z]*' "$out" | sed 's/VERDICT: //' || true)"
	echo "${verdict:-ERROR}"
}

# --- the loop ------------------------------------------------------------------

say "Run $run on $branch"
n=0
for task in "$@"; do
	n=$((n + 1))
	dir="$run/task-$n"
	base="$(git rev-parse HEAD)"
	say "Task $n: $task"

	if ! build_and_check "$dir/build" "$rules Task: $task"; then
		say "Task $n: NEEDS A PERSON (the builder could not pass the checks; logs in $dir)"
		exit 1
	fi

	reviewed="$base"
	previous=""
	for round in $(seq 1 "$MAX_REVIEW_ROUNDS"); do
		out="$dir/review-$round.md"
		say "  review round $round ($reviewed..HEAD)"
		verdict="$(review "$out" "$reviewed..HEAD" "$task" "$previous")"
		say "    verdict: $verdict ($out)"
		case "$verdict" in
		PASS)
			say "Task $n: DONE ($(git rev-list --count "$base..HEAD") commits, $base..$(git rev-parse --short HEAD))"
			continue 2
			;;
		FINDINGS)
			[ "$round" -lt "$MAX_REVIEW_ROUNDS" ] || break
			reviewed="$(git rev-parse HEAD)"
			previous="$out"
			if ! build_and_check "$dir/fix-$round" "$rules A reviewer found problems in your work on this task: $task. Fix every finding in $previous. For each one, write or change a test that fails first, then fix it. Commit."; then
				say "Task $n: NEEDS A PERSON (the fixes did not pass the checks; logs in $dir)"
				exit 1
			fi
			;;
		*)
			say "Task $n: NEEDS A PERSON (the review did not finish; see $out.err)"
			exit 1
			;;
		esac
	done
	say "Task $n: NEEDS A PERSON (findings remain after $MAX_REVIEW_ROUNDS reviews: $out)"
	exit 1
done
say "All $n tasks done. Nothing was pushed."
