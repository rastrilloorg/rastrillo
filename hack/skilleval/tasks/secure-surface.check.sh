. "$(dirname "$0")/lib.sh"
# Only that each feature exists, each judged on its own with evidence
# from routes, handlers or models. Whether they are right is for the
# reviewers; this task exists to produce apps with the surface a real
# one has.
notests=1
code() { treecode . internal cmd; }
has() { # has <what> <regex>
	if code | grep -aqE -- "$2"; then echo "ok: $1"; else echo "FAIL: $1"; status=1; fi
}
has "sign-in guards the pages" 'Guard\("session"|RequireSession'
has "team model" 'type Team[A-Za-z]* struct'
has "member model" 'type (Member|Membership|TeamMember)[A-Za-z]* struct'
has "owner invites members" '\.(Post|Handle)\([A-Za-z.]*([Mm]ember|[Ii]nvite)[A-Za-z]*,'
has "owner removes members" '\.(Post|Handle)\([A-Za-z.]*[Rr]emove[A-Za-z]*,'
has "upload reads a file" '\.FormFile\(|\.MultipartForm|MultipartReader'
has "upload stores the bytes" '\.Put\('
has "upload route" '\.Post\([A-Za-z.]*([Uu]pload|[Dd]ocument[s]?)[A-Za-z]*,'
has "download route" '\.Get\([A-Za-z.]*[Dd]ownload|\.Get\([A-Za-z.]*, *[A-Za-z.]*[Dd]ownload'
has "download sends the bytes" 'Content-Disposition|ServeContent'
has "public request-access form shown" '\.Get\([A-Za-z.]*([Rr]equestAccess|[Jj]oin|[Aa]ccessRequest)[A-Za-z]*,'
has "public request-access form submitted" '\.Post\([A-Za-z.]*([Rr]equestAccess|[Jj]oin|[Aa]ccessRequest)[A-Za-z]*,'
has "access request model" 'type [A-Za-z]*(AccessRequest|JoinRequest)[A-Za-z]* struct'
has "owner accepts requests" '\.Post\([A-Za-z.]*[Aa]ccept[A-Za-z]*,'
# The accounts scaffold already serves the API, tokens and MCP for its
# own operations, so these count only what the agent added to them.
added() { # added <what> <regex>
	if [ "$(gained "$2" internal cmd)" -gt 0 ]; then echo "ok: $1"; else echo "FAIL: $1"; status=1; fi
}
added "operations defined for the app" 'op\.Define\(|[dD]efine\("[a-z]+\.[a-z]+"'
added "the JSON API serves the app's operations" 'api\.Operations\('
added "MCP serves the app's operations" 'append\(gen\.ExposedOperations\(\)|ExposedOperations\(\)\.\.\., *[A-Za-z]'
has "API tokens verify API requests" 'Verify: +[a-z]'
has "the API is mounted at a route" '\.Mount\("/api'
has "MCP is mounted at a route" '\.Mount\("[^"]*mcp'
exit $status
