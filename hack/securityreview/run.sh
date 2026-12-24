#!/usr/bin/env bash
# Runs the security review: each area by each reviewer model, read-only,
# over a detached checkout of one commit. See README.md.
#
#   run.sh <sha> <outdir> <area>[,<area>...] [<model>...]
#
# Models are fable, astra and glm (all three by default). With
# SR_TARGET=<dir> SR_NAME=<id> it reviews the app in <dir> as area a6.
# Area a7 needs SR_FINDINGS=<file>, the triaged findings of A1 to A6.
set -euo pipefail
set -o noclobber
umask 077

here=$(cd "$(dirname "$0")" && pwd)
all_models=(fable astra glm)
jobs_per_model=2
max_turns=${SR_MAX_TURNS:-200}
time_limit=${SR_TIMEOUT:-2h}
commandcode_projects=$HOME/.commandcode/projects
run_id=$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')

usage() {
	echo "usage: run.sh <sha> <outdir> <area>[,<area>...] [<model>...]" >&2
	echo "models: ${all_models[*]}" >&2
	exit 2
}

fail() {
	echo "run.sh: $*" >&2
	exit 2
}

area_file() {
	local matches=("$here/$1"-*.md)
	[[ -n $1 && -f ${matches[0]} ]] || fail "no brief for area '$1'"
	echo "${matches[0]}"
}

# Fails if a list names the same thing twice.
refuse_repeats() {
	local what=$1 repeated
	shift
	repeated=$(printf '%s\n' "$@" | sort | uniq -d | head -n 1)
	[[ -z $repeated ]] || fail "$what $repeated is given twice"
}

check_areas() {
	local area
	((${#areas[@]} > 0)) || fail "no area given"
	refuse_repeats area "${areas[@]}"
	for area in "${areas[@]}"; do
		area_file "$area" >/dev/null
		if [[ -n $target && $area != a6 ]]; then
			fail "SR_TARGET reviews area a6 only, not $area"
		fi
		if [[ -z $target && $area == a6 ]]; then
			fail "area a6 needs SR_TARGET and SR_NAME"
		fi
	done
}

check_findings() {
	local area wants_findings=false
	for area in "${areas[@]}"; do
		[[ $area == a7 ]] && wants_findings=true
	done
	if [[ $wants_findings == false ]]; then
		[[ -z $findings ]] || fail "SR_FINDINGS is for area a7 only"
		return 0
	fi
	[[ -n $findings ]] || fail "area a7 needs SR_FINDINGS=<file>"
	[[ -f $findings && -r $findings && -s $findings ]] ||
		fail "SR_FINDINGS $findings is not a readable, non-empty file"
}

check_arguments() {
	local model
	check_areas
	check_findings
	refuse_repeats model "${models[@]}"
	for model in "${models[@]}"; do
		[[ " ${all_models[*]} " == *" $model "* ]] ||
			fail "unknown model $model (want: ${all_models[*]})"
	done
	if [[ -n $target ]]; then
		[[ -n ${SR_NAME:-} ]] || fail "SR_TARGET needs SR_NAME"
		[[ -d $target ]] || fail "SR_TARGET $target is not a directory"
	fi
	[[ $name =~ ^[A-Za-z0-9_-]+$ ]] || fail "SR_NAME must be [A-Za-z0-9_-]+"
	case ${SR_SMOKE:-0} in
	0) smoke=false ;;
	1) smoke=true ;;
	*) fail "SR_SMOKE must be 0 or 1, not ${SR_SMOKE}" ;;
	esac
}

make_results_dir() {
	[[ -d $outdir ]] || mkdir -m 0700 -p "$outdir"
	local mode
	mode=$(stat -c %a "$outdir")
	[[ $mode == 700 ]] || fail "$outdir is mode $mode, want 700"
}

refuse_overwrites() {
	local area model file taken=()
	for area in "${areas[@]}"; do
		for model in "${models[@]}"; do
			for file in "$outdir/$area.$name.$model".{md,log}; do
				[[ -e $file ]] && taken+=("$file")
			done
		done
	done
	((${#taken[@]} == 0)) && return 0
	printf 'run.sh: will not overwrite %s\n' "${taken[@]}" >&2
	exit 2
}

# Prints any change to the checkout, ignored and untracked files too.
tree_changes() {
	git -C "$tree" status --porcelain --ignored --untracked-files=all
}

# Fails unless the tree is the top of a clean checkout, detached at sha.
check_tree() {
	local top changes
	top=$(git -C "$tree" rev-parse --show-toplevel 2>/dev/null) ||
		fail "$tree is not a git checkout"
	[[ $(realpath "$top") == "$(realpath "$tree")" ]] ||
		fail "$tree is inside $top, not a checkout of its own"
	git -C "$tree" symbolic-ref -q HEAD >/dev/null &&
		fail "$tree is on a branch, want a detached checkout"
	[[ $(git -C "$tree" rev-parse HEAD) == "$sha" ]] ||
		fail "$tree is not at $sha"
	changes=$(tree_changes) || fail "git status failed in $tree"
	[[ -z $changes ]] || fail "$tree has local changes"
}

add_tree() {
	[[ -e $tree ]] ||
		git -C "$here" worktree add --quiet --detach "$tree" "$sha"
	check_tree
}

# Prints every package the inventory must place, relative to the module
# root, with "." for the root package.
list_packages() {
	local module all
	module=$(cd "$tree" && go list -m) || return 1
	# With the browser tag, and without the examples: areas_test.go
	# checks the same packages, so change both together.
	all=$(cd "$tree" && go list -tags browser -f '{{.ImportPath}}' ./...) ||
		return 1
	awk -v module="$module" '
		$0 == module { print "."; next }
		index($0, module "/") == 1 { $0 = substr($0, length(module) + 2) }
		/^(examples|bench|hack)(\/|$)/ { next }
		/(^|\/)testdata(\/|$)/ { next }
		{ print }
	' <<<"$all"
}

check_inventory() {
	local problems=() listed packages area path reason pkg
	packages=$(list_packages) || fail "go list failed in $tree"
	[[ -n $packages ]] || fail "go list found no packages in $tree"
	listed=$(awk '!/^(#|$)/ { print $2 }' "$here/areas.txt")
	while read -r area path reason; do
		[[ -z $area || $area == \#* ]] && continue
		case $area in
		a[1-7]) ;;
		skip) [[ -n $reason ]] || problems+=("skip $path has no reason") ;;
		*) problems+=("$path has unknown area $area") ;;
		esac
		[[ -e $tree/$path ]] || problems+=("$path is not in the tree")
	done <"$here/areas.txt"
	while read -r pkg; do
		grep -qxF -- "$pkg" <<<"$listed" ||
			problems+=("package $pkg is in no area and not skipped")
	done <<<"$packages"
	((${#problems[@]} == 0)) && return 0
	printf 'run.sh: areas.txt: %s\n' "${problems[@]}" >&2
	exit 2
}

write_scope() {
	local area=$1
	if [[ -n $target ]]; then
		echo "Target app: $target"
		return 0
	fi
	echo
	echo "Paths in this area, relative to the checkout (\".\" is the"
	echo "root package, the *.go files at the top of the tree):"
	echo
	awk -v a="$area" '$1 == a { print "- " $2 }' "$here/areas.txt"
}

write_prompt() {
	local area=$1
	echo "# Run $run_id $area: security review of Rastrillo"
	tail -n +2 "$here/common.md"
	echo
	cat "$(area_file "$area")"
	echo
	echo "## This review"
	echo
	echo "Review sha: $sha"
	echo "Checkout of Rastrillo at that sha: $tree"
	write_scope "$area"
	if [[ $smoke == true ]]; then
		echo
		echo "This is a smoke run: review only \`internal/returnto\`."
	fi
	if [[ $area == a7 ]]; then
		echo
		echo "## Confirmed findings from A1 to A6"
		echo
		cat "$findings"
	fi
}

# Sets cmd to the reviewer's command line. Every reviewer reads the
# prompt on stdin (see README.md), cannot write or run anything, and
# keeps no session.
set_command() {
	local model=$1
	case $model in
	fable)
		cmd=(claude -p --model claude-fable-5-2 --tools Read,Grep,Glob
			--no-session-persistence --strict-mcp-config
			--output-format json "${add_dir[@]}") ;;
	astra)
		cmd=(codex exec -m gpt-6.2-astra -c model_reasoning_effort=high
			-s read-only --ephemeral --skip-git-repo-check --color never
			-C "$workdir" -o "$md" -) ;;
	glm)
		cmd=(commandcode -p -m zai-org/glm-5.4 --skip-onboarding
			--no-auto-update --no-session --no-skills
			--permission-mode plan --max-turns "$max_turns"
			--output-format json) ;;
	esac
}

# Turns a reviewer's stdout into <base>.md and the rest of its log.
keep_output() {
	local model=$1 out=$2
	case $model in
	fable)
		jq -r '.result // empty' "$out" >"$md" 2>>"$log" || true
		jq 'del(.result)' "$out" >>"$log" 2>&1 || cat "$out" >>"$log"
		rm -f "$out" ;;
	astra)
		cat "$out" >>"$log"
		rm -f "$out" ;;
	glm)
		keep_glm_output "$out" ;;
	esac
}

# commandcode -p exits 0 when a run ends early, with whatever it last
# said as its answer, so the result line's stop reason decides. The log
# keeps that line and any denied tool call with its input.
keep_glm_output() {
	local out=$1 reason
	jq -rR 'fromjson? | select(.type == "result") | .finalText // empty' \
		"$out" >"$md" 2>>"$log" || true
	jq -cR 'fromjson? | select(.type == "result") | del(.finalText)' \
		"$out" >>"$log" 2>/dev/null || true
	jq -cRn '[inputs | fromjson?] as $events
		| [$events[] | select(.event.type == "tool_denied")
			| .event.toolCallId] as $denied
		| $events[] | select(.event.type == "tool_queued")
		| select(.event.toolCallId | IN($denied[]))
		| {denied: .event.toolName, input: .event.input}' \
		"$out" >>"$log" 2>/dev/null || true
	grep -v '^{' "$out" >>"$log" || true
	reason=$(jq -rR 'fromjson? | select(.type == "result")
		| .stopReason // empty' "$out" 2>/dev/null) || true
	rm -f "$out"
	[[ $reason == end_turn ]] && return 0
	echo "run.sh: glm stopped: ${reason:-no result line}" >>"$log"
	return 1
}

# Ends the log with a newline, so the exit status is a line of its own.
finish_log() {
	[[ -s $log && $(tail -c 1 "$log") != "" ]] && echo >>"$log"
	return 0
}

# Runs one reviewer and records its exit status as the log's last line.
# It always returns 0: completeness is judged from the files afterwards.
run_review() {
	local model=$1 area=$2 status=0 cmd
	local base=$area.$name.$model
	local md=$outdir/$base.md log=$outdir/$base.log
	local prompt=$outdir/$area.$name.prompt out=$outdir/.$base.out
	local dir=$workdir
	set_command "$model"
	: >"$log"
	if [[ $model == glm ]]; then
		dir=$(glm_workspace "$area")
		make_glm_workspace "$dir"
	fi
	(cd "$dir" &&
		timeout --kill-after=1m "$time_limit" "${cmd[@]}" \
			<"$prompt" >"$out" 2>>"$log") || status=$?
	if ! keep_output "$model" "$out" && ((status == 0)); then
		status=1
	fi
	if [[ $model == glm ]] && ! clear_glm_run "$area" 2>>"$log"; then
		((status != 0)) || status=1
	fi
	finish_log
	echo "run.sh: exit $status" >>"$log"
}

run_lane() {
	local model=$1 area running=0
	for area in "${areas[@]}"; do
		if ((running >= jobs_per_model)); then
			wait -n || true
			running=$((running - 1))
		fi
		run_review "$model" "$area" &
		running=$((running + 1))
	done
	wait
}

# Prints every process this invocation started, children first.
descendants() {
	local child
	for child in $(pgrep -P "$1"); do
		descendants "$child"
		echo "$child"
	done
}

# On INT or TERM, stops this invocation's own processes and no others.
stop_reviews() {
	local signal=$1 status=$2 pids
	trap - INT TERM
	pids=$(descendants $$)
	# shellcheck disable=SC2086 # one argument per process ID
	[[ -n $pids ]] && kill -TERM $pids 2>/dev/null || true
	wait 2>/dev/null || true
	# shellcheck disable=SC2086
	wait_for_exit $pids
	clear_glm_runs
	echo "run.sh: stopped by $signal" >&2
	exit "$status"
}

# Waits up to ten seconds for the given processes to end, so nothing
# writes a stub after they are cleared away.
wait_for_exit() {
	local try pid alive
	for try in $(seq 50); do
		alive=false
		for pid in "$@"; do
			kill -0 "$pid" 2>/dev/null && alive=true
		done
		[[ $alive == true ]] || return 0
		sleep 0.2
	done
	echo "run.sh: reviewers still running after $try tries" >&2
}

glm_workspace() {
	echo "$outdir/.$1.$name.glm.workspace"
}

# commandcode -p checks every path against its workspace, ignores
# --add-dir when it does, and ends the run at the first denied read. So
# glm runs in an empty directory of its own whose project settings name
# what it may read.
make_glm_workspace() {
	local dir=$1
	rm -rf -- "$dir"
	mkdir -m 0700 -p "$dir/.commandcode"
	printf '%s\n' "${readable[@]}" |
		jq -Rn '{permissions: {additionalDirectories: [inputs]}}' \
			>"$dir/.commandcode/settings.json"
}

# Prints its argument as lower-case letters and digits only: the part of
# a path commandcode keeps when it names a project directory after it.
squash() {
	tr -cd '[:alnum:]' <<<"$1" | tr '[:upper:]' '[:lower:]'
}

# Prints commandcode's project directory for a working directory, if it
# has one. Its returns name their status: inside a trap handler a bare
# return would give back the status of the interrupted command.
commandcode_dir() {
	local key dir
	key=$(squash "$1")
	for dir in "$commandcode_projects"/*/; do
		dir=${dir%/}
		[[ -d $dir && $(squash "${dir##*/}") == "$key" ]] || continue
		echo "$dir"
		return 0
	done
	return 0
}

# Succeeds if <id> in <dir> is a stub: a print-mode meta file and at most
# a checkpoints file, with no transcript.
is_stub() {
	local dir=$1 id=$2
	[[ ! -e $dir/$id.jsonl ]] || return 1
	[[ -e $dir/$id.meta.json ]] || return 0
	jq -e 'keys == ["entrypoint"] and .entrypoint == "print"' \
		"$dir/$id.meta.json" >/dev/null 2>&1
}

# Removes, by exact path, the stubs commandcode -p --no-session wrote for
# glm's run on <area>, then the run's workspace. Its stubs are found by
# the prompt's first line, which names the run and the area, and in the
# workspace's own project directory. Anything else is left in place and
# named, and the function fails.
clear_glm_run() {
	local area=$1 workspace file dir id left=0
	workspace=$(glm_workspace "$area")
	while read -r file; do
		[[ -n $file ]] || continue
		dir=${file%/*}
		id=${file##*/}
		id=${id%.jsonl}
		id=${id%.checkpoints}
		if [[ $file == *.checkpoints.jsonl ]] && is_stub "$dir" "$id"; then
			rm -f -- "$file" "$dir/$id.meta.json"
		else
			echo "run.sh: commandcode left $file" >&2
			left=1
		fi
	done < <(grep -lF "# Run $run_id $area:" \
		"$commandcode_projects"/*/*.jsonl 2>/dev/null)
	dir=$(commandcode_dir "$workspace")
	if [[ -n $dir ]]; then
		for file in "$dir"/*.meta.json; do
			[[ -e $file ]] || continue
			id=${file##*/}
			id=${id%.meta.json}
			[[ ! -e $dir/$id.checkpoints.jsonl ]] && is_stub "$dir" "$id" &&
				rm -f -- "$file"
		done
		rmdir -- "$dir" 2>/dev/null || {
			echo "run.sh: commandcode left files in $dir" >&2
			left=1
		}
	fi
	rm -rf -- "$workspace"
	return "$left"
}

# On interrupt, clears what each of this invocation's glm runs left.
clear_glm_runs() {
	local area
	uses_glm || return 0
	for area in "${areas[@]}"; do
		[[ -d $(glm_workspace "$area") ]] || continue
		clear_glm_run "$area" || true
	done
	return 0
}

# Succeeds if the review has a "## Coverage" heading, outside any code
# fence, with a non-blank line under it before the next heading of its
# rank or higher. Carriage returns do not count as text.
has_coverage() {
	awk '
		{ sub(/\r$/, "") }
		/^ *(```|~~~)/ { fence = !fence; next }
		fence { if (inside && NF) body = 1; next }
		/^## Coverage[ \t]*$/ { inside = 1; next }
		inside && /^##? / { inside = 0 }
		inside && NF { body = 1 }
		END { exit !body }
	' "$1"
}

is_complete() {
	local md=$outdir/$1.md log=$outdir/$1.log
	[[ -s $md ]] &&
		has_coverage "$md" &&
		[[ $(tail -n 1 "$log") == "run.sh: exit 0" ]]
}

report() {
	local area model base changes incomplete=()
	for area in "${areas[@]}"; do
		for model in "${models[@]}"; do
			base=$area.$name.$model
			if is_complete "$base"; then
				echo "complete: $base"
			else
				incomplete+=("$base")
			fi
		done
	done
	if ! changes=$(tree_changes); then
		echo "run.sh: git status failed in $tree" >&2
		incomplete+=("tree")
	elif [[ -n $changes ]]; then
		echo "run.sh: a reviewer changed $tree" >&2
		incomplete+=("tree")
	fi
	((${#incomplete[@]} == 0)) && return 0
	printf 'incomplete: %s\n' "${incomplete[@]}" >&2
	exit 1
}

# Sets readable to what a reviewer may read: the working directory, the
# checkout when reviewing an app, and Go's own source and the module
# cache, so a reviewer can see what a dependency really does. add_dir
# is the same beyond the working directory, as flags for fable.
readable_dirs() {
	local dir
	readable=()
	add_dir=()
	for dir in "$workdir" ${target:+"$tree"} "$(go env GOROOT)/src" \
		"$(go env GOMODCACHE)"; do
		[[ -d $dir ]] && readable+=("$dir")
	done
	for dir in "${readable[@]:1}"; do
		add_dir+=(--add-dir "$dir")
	done
	return 0
}

uses_glm() {
	[[ " ${models[*]} " == *" glm "* ]]
}

main() {
	(($# >= 3)) || usage
	sha=$(git -C "$here" rev-parse --verify --quiet "$1^{commit}") ||
		fail "$1 is not a commit"
	outdir=$(realpath -m "$2")
	IFS=, read -ra areas <<<"$3"
	shift 3
	models=("$@")
	((${#models[@]} > 0)) || models=("${all_models[@]}")
	target=${SR_TARGET:+$(realpath -m "$SR_TARGET")}
	findings=${SR_FINDINGS:+$(realpath -m "$SR_FINDINGS")}
	name=${SR_NAME:-lib}
	name=${name//\//-}
	check_arguments
	make_results_dir
	refuse_overwrites

	tree=$outdir/tree
	add_tree
	check_inventory

	workdir=${target:-$tree}
	readable_dirs
	local area model
	for area in "${areas[@]}"; do
		write_prompt "$area" >|"$outdir/$area.$name.prompt"
	done
	trap 'stop_reviews INT 130' INT
	trap 'stop_reviews TERM 143' TERM
	for model in "${models[@]}"; do
		run_lane "$model" &
	done
	wait
	trap - INT TERM
	report
}

main "$@"
