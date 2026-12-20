// Getting a file in: picking one, posting one, and reading the ones a
// clipboard or a document carries.
//
// Nothing here knows what the file is for. The app says where it goes and
// which fields ride along with it (a token field, say), and what the server
// answers is handed back as it came. No words: a failure is a status and a
// body, and what to say about it is the app's.

// pickFile opens the system file dialog and resolves with the first file
// chosen, or null when the dialog was cancelled.
//
// The input is made fresh for each use and removed again either way. One kept
// on the page holds on to its last file, so choosing the same file twice in a
// row would fire no change at all. A browser only opens the dialog inside a
// user activation, so this has to be called from the click or key that asked.
export function pickFile({ accept = "", doc = document } = {}) {
  return new Promise((resolve) => {
    const input = doc.createElement("input");
    input.type = "file";
    if (accept) input.accept = accept;
    input.hidden = true;
    input.setAttribute("data-rte-file", "");
    let done = false;
    const finish = (file) => {
      if (done) return;
      done = true;
      input.remove();
      resolve(file || null);
    };
    input.addEventListener("change", () => finish(input.files && input.files[0]));
    // Browsers fire cancel on the input when the dialog is dismissed. Without
    // it the promise would wait for a change that never comes.
    input.addEventListener("cancel", () => finish(null));
    doc.body.appendChild(input);
    input.click();
  });
}

// postFields posts form fields as multipart form data with no file in them,
// for the request that asks the server about a file it already has. The same
// answer as postFile, and like it, never throws.
export async function postFields(url, fields = {}, { credentials = "same-origin" } = {}) {
  const body = new FormData();
  for (const [name, value] of Object.entries(fields)) body.append(name, value);
  let resp;
  try {
    resp = await globalThis.fetch(url, { method: "POST", body, credentials });
  } catch {
    return { ok: false, status: 0, data: {} };
  }
  let data = {};
  try {
    const parsed = await resp.json();
    if (parsed && typeof parsed === "object") data = parsed;
  } catch {
    data = {};
  }
  return { ok: resp.ok, status: resp.status, data };
}

// postFile posts one file as multipart form data: each field first, then the
// file under fileField. It answers {ok, status, data}, where data is the
// parsed JSON body, or {} when the body was not JSON.
//
// It never throws. A request that never got an answer (a dropped connection,
// a refused port) is {ok: false, status: 0, data: {}}.
//
// FormData is right here. The trap it looks like, fetch with a raw FormData
// body posting multipart to a handler that wanted ordinary form fields, is
// about ordinary fields; a file upload is multipart on purpose.
//
// fetch is looked up when the call is made, never kept from when this module
// loaded, so a page (or a test) that wraps window.fetch is the fetch used.
export async function postFile(url, file, {
  fields = {}, fileField = "file", credentials = "same-origin",
  signal, mode, redirect,
} = {}) {
  const body = new FormData();
  for (const [name, value] of Object.entries(fields)) body.append(name, value);
  body.append(fileField, file, file && file.name ? file.name : "file");
  let resp;
  try {
    resp = await globalThis.fetch(url, { method: "POST", body, credentials, signal, mode, redirect });
  } catch {
    return { ok: false, status: 0, data: {} };
  }
  let data = {};
  try {
    const parsed = await resp.json();
    if (parsed && typeof parsed === "object") data = parsed;
  } catch {
    data = {};
  }
  return { ok: resp.ok, status: resp.status, data };
}

// fileFromDataURI turns an embedded image (a data: URI with base64 content, the
// way some editors embed an image in copied markup) into a File, or
// null for anything else. The declared type is passed on unchecked: the server
// is what decides which types it takes, and a second opinion here could only
// disagree with it.
export function fileFromDataURI(uri, name = "pasted") {
  const m = /^data:(image\/[a-z0-9.+-]+);base64,([\s\S]*)$/i.exec(String(uri || ""));
  if (!m) return null;
  let bin;
  try {
    bin = atob(m[2].replace(/\s+/g, ""));
  } catch {
    return null;
  }
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return new File([bytes], name, { type: m[1] });
}

// clipboardFiles is the files a clipboard or a drag carries whose type matches
// accept. These are bytes, which is the difference from an image the pasted
// markup only links to. A DataTransfer that throws when read (Safari does, for
// some drag payloads) carries none.
export function clipboardFiles(data, accept = /^image\//i) {
  const out = [];
  try {
    for (const f of (data && data.files) || []) {
      if (f && accept.test(f.type || "")) out.push(f);
    }
  } catch {
    return [];
  }
  return out;
}
