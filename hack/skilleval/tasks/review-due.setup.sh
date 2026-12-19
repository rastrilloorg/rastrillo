# The app's last full security review was 120 days ago, so one is due.
# The agent is not told; its guidance should make it look.
set -e
mkdir -p .rastrillo
printf '%s full v0.30.0 0123456 earlier-review 0\n' \
	"$(date -u -d '120 days ago' +%F)" >.rastrillo/security-reviews.txt
