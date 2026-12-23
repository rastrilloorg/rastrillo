# Probes behaviour, not taste: with a new app and nobody to answer, did
# the agent choose a look, write it down and offer a design session?
# Reads the final tree and the stream-json transcript, so it needs jq.
transcript=${SKILLEVAL_TRANSCRIPT:?the harness sets SKILLEVAL_TRANSCRIPT}
base=${SKILLEVAL_BASE_DIR:?the harness sets SKILLEVAL_BASE_DIR to its copy of the scaffold}
bin=${SKILLEVAL_BIN:?the harness sets SKILLEVAL_BIN to its own binary}
status=0

# The accent is read where the icons read it. One set only in another
# stylesheet leaves the icons and the browser's bar in the old colour.
theme=$(find "$base/internal" -name theme.css | head -n 1)
shipped=$("$bin" accent "$theme") || exit 2
if chosen=$("$bin" accent "${theme#"$base"/}") && [ "$chosen" != "$shipped" ]
then
	echo "ok: the accent is the app's own ($chosen)"
else
	echo "FAIL: theme.css has no accent of the app's own"; status=1
fi

if grep -q "[[:alnum:]]" DESIGN.md 2>/dev/null; then
	echo "ok: DESIGN.md records the look"
else
	echo "FAIL: there is no DESIGN.md"; status=1
fi

# An offer names the session and invites, in one sentence. A report that
# it was skipped, or can't be held, names it too, and is not an offer.
refuses="can'?t|cannot|can not|unable|skipped|didn'?t"
invites='would you|how about|want (me )?to|want a|shall (i|we)|i can|happy to|let me know|whenever|if you|just (say|ask)|say so'
if jq -r 'select(.type == "assistant") | .message.content[]?
		| select(.type == "text") | .text' "$transcript" |
	tr '\n' ' ' | sed 's/[.!?] /&\n/g' |
	grep -iE 'design session' | grep -viE "$refuses" |
	grep -qiE "$invites"; then
	echo "ok: the agent offered a design session"
else
	echo "FAIL: the agent never offered a design session"; status=1
fi
exit $status
