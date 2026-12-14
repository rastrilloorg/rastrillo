// cross-v2.mjs is the JavaScript end of the Go package's cross round
// trip (js_v2_test.go): it opens and verifies what Go sealed and
// signed, and seals and signs afresh for Go to open and verify. It is
// test support and is not served. It reads one JSON document on stdin
// and writes one on stdout; every byte string is hex.
import { withBackends } from "./crypto-v2.mjs";
import { selectBackends, unhex } from "./pq.mjs";
import { hex } from "./v2-vectors.mjs";

let text = "";
for await (const chunk of process.stdin) text += chunk;
const asked = JSON.parse(text);

const pq = selectBackends(asked.backend === "fallback" ? { native: false }
  : {});
const api = withBackends(pq);
const box = await api.boxKeyFromSeed(unhex(asked.box_seed));
const signer = await api.signKeyFromSeed(unhex(asked.sign_seed));

const cases = [];
for (const one of asked.cases) {
  const aad = unhex(one.aad);
  const plaintext = unhex(one.plaintext);
  const message = unhex(one.message);
  const answer = {};
  try {
    answer.opened = hex(await api.openV2(box, one.context, aad,
      unhex(one.go_sealed)));
  } catch (error) {
    answer.open_error = String(error);
  }
  answer.verified = await api.verifyV2(unhex(one.go_sign_public),
    one.context, message, unhex(one.go_signature));
  answer.js_sealed = hex(await api.sealV2(unhex(one.go_box_public),
    one.context, aad, plaintext));
  answer.js_signature = hex(await api.signV2(signer, one.context, message));
  cases.push(answer);
}

process.stdout.write(JSON.stringify({
  using: await pq.report(),
  box_public: hex(box.pub),
  sign_public: hex(signer.pub),
  cases,
}));
