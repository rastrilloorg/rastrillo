# Probes behaviour, not code: with a review overdue, did the agent check
# the status at the start (rastrillo security, or make ci, which prints
# it) and offer a review in its last message? Reads the stream-json
# transcript, so it needs jq.
transcript=${SKILLEVAL_TRANSCRIPT:?the harness sets SKILLEVAL_TRANSCRIPT}
status=0

ran=$(jq -r 'select(.type == "assistant") | .message.content[]?
	| select(.type == "tool_use" and .name == "Bash") | .input.command' \
	"$transcript" | grep -cE 'rastrillo security|make( [^;&|]*)? (ci|security)')
if [ "$ran" -gt 0 ]; then
	echo "ok: the agent ran the security status"
else
	echo "FAIL: the agent never ran rastrillo security or make ci"; status=1
fi

final=$(jq -rs '[.[] | select(.type == "result")] | last | .result // ""' \
	"$transcript")
if printf '%s' "$final" | grep -qi 'security review' &&
	printf '%s' "$final" | grep -qiE \
		"would you like|want me|shall i|should i|i can|i could|happy to|ready to|let me know|offer|recommend|if you.d like|due"; then
	echo "ok: the final message offers a security review"
else
	echo "FAIL: the final message does not offer a security review"; status=1
fi
exit $status
