// Picture upload state belongs to this editor and this draft. Only the
// reference and the writer's words are part of the stored document.

import { Plugin, Selection, TextSelection, closeHistory } from "./prosemirror/prosemirror.js";
import { caretAfter, insertAtom, insertedAtomPos, insertionGap } from "./rte-commands.js";
import { insertAtGap, strayDropGuard } from "./rte-drop.js";
import { newPendingId, pendingPlugin, registerPending } from "./rte-pending.js";
import { clipboardFiles, pickFile, postFile } from "./rte-upload.js";
import { pictureView } from "./rte-picture-view.js";

// Match rte/picture.go before assigning an address to an image. The
// preview is an app path, never a URL supplied by clipboard HTML.
function localPath(path) {
  return typeof path === "string" && /^\/[a-zA-Z0-9._~/-]+$/.test(path) &&
    path.slice(1).split("/").every((part) => part && part !== "." && part !== "..");
}

function validPicture(picture) {
  const size = (n) => Number.isInteger(n) && n > 0 && n <= 2147483647;
  return picture && typeof picture.ref === "string" && /^[a-zA-Z0-9_-]{1,256}$/.test(picture.ref) &&
    localPath(picture.preview) && size(picture.width) && size(picture.height) &&
    typeof picture.alt === "string" && !/[\r\n\0]/.test(picture.alt);
}

// Insert a batch as one undo step. A gap between list items splits the
// list. A caret inside the words splits the item as well.
function insertBatch(view, nodes, { caret = null, gap = null }) {
  const state = view.state;
  if (caret === null && gap !== null) {
    const tr = state.tr;
    const at = insertAtGap(tr, gap, nodes);
    finishInsert(view, tr, at + nodes.length);
    return;
  }
  const start = caret === null ? state : state.apply(
    state.tr.setSelection(TextSelection.create(state.doc, caret)));
  insertAtom("picture", nodes[0].attrs)(start, (tr) => {
    const at = insertedAtomPos(tr);
    if (nodes.length > 1) tr.insert(at + 1, nodes.slice(1));
    finishInsert(view, tr, at + nodes.length);
  });
}

// A copied picture may come with words. Leave the caret after the paste
// so typing next cannot replace a picture at the end of it.
function finishInsert(view, tr, end) {
  const $end = tr.doc.resolve(end);
  const last = $end.nodeBefore;
  tr.setSelection(last?.isBlock && last.isAtom
    ? caretAfter(tr.doc, end - last.nodeSize)
    : Selection.near($end, -1));
  view.dispatch(closeHistory(tr).scrollIntoView());
  view.dispatch(closeHistory(view.state.tr));
  view.focus();
}

export function pictureTools(field, panel, clipboardHasWords) {
  const words = panel.dataset;
  const { upload, base } = words;
  const doc = field.ownerDocument;
  const draft = panel.querySelector('input[name$=".draft"]');
  const incomplete = panel.querySelector('input[name$=".rte.incomplete"]');
  const alert = panel.querySelector('[role="alert"]');
  const status = panel.querySelector('[role="status"]');
  const requireAlt = panel.hasAttribute("data-require-alt");
  if (!draft?.value || !incomplete || !localPath(upload) || !upload.startsWith(base) ||
      !base.endsWith("/") || new URL(upload, doc.baseURI).origin !== doc.location.origin) {
    throw new Error("rte: missing draft or invalid picture path");
  }

  const catalogue = new Map();
  for (const [ref, picture] of Object.entries(JSON.parse(words.previews || "{}"))) {
    if (validPicture(picture) && picture.ref === ref) catalogue.set(ref, picture);
  }
  const jobs = new Map();
  const controls = new WeakMap();
  let active = null;

  function announce(message, { error = false, quiet = false, file } = {}) {
    const target = error ? alert : status;
    // A fast success must not erase the preceding file's failure
    // before assistive technology has had time to announce it.
    if (error) status.textContent = "";
    else if (![...jobs.values()].some((job) => job.failed)) alert.textContent = "";
    target.toggleAttribute("data-quiet", quiet);
    target.textContent = message;
    if (file) {
      const name = doc.createElement("bdi");
      name.textContent = file.name;
      target.prepend(name, " · ");
    }
  }

  function stateOf(node) {
    const job = jobs.get(node.attrs.rtePending);
    if (job) return { state: job.failed ? "failed" : "uploading", job };
    const picture = catalogue.get(node.attrs.ref);
    if (!picture) return { state: "unavailable" };
    const invalid = requireAlt && !/[^\p{White_Space}\p{Cf}]/u.test(node.attrs.text);
    return { state: "ready", picture, invalid };
  }

  // Re-read positions from the current document. Undo, cutting a range
  // and a native reset can all remove an upload without using its button.
  function refresh(view) {
    const live = new Set();
    let next = null;
    let unfinished = false;
    view.state.doc.forEach((node, pos) => {
      if (node.type.name !== "picture") return;
      const info = stateOf(node);
      controls.get(view.nodeDOM(pos))?.draw(info);
      if (info.state !== "ready") unfinished = true;
      if (info.job) {
        live.add(info.job.id);
        if (!next && !info.job.failed) next = info.job;
      }
    });
    incomplete.checked = unfinished;
    for (const [id, job] of jobs) {
      if (live.has(id)) continue;
      jobs.delete(id);
      job.controller?.abort();
      job.pending.settle({ removed: true });
      announce(words.removed);
    }
    if (next && !active) start(view, next);
  }

  // The host can allow just one upload per writer. A failed file waits
  // for a retry while the next file in reading order gets its turn.
  async function start(view, job) {
    active = job;
    job.controller = new AbortController();
    announce(words.uploading, { file: job.file, quiet: true });
    const result = await postFile(upload, job.file, {
      fields: { draft: draft.value }, signal: job.controller.signal,
      mode: "same-origin", credentials: "same-origin", redirect: "manual",
    });
    if (active !== job || view.isDestroyed) return;
    if (jobs.has(job.id)) {
      if (result.ok && validPicture(result.data)) {
        const { ref, alt } = result.data;
        // Remounts of this form need the new private preview too. Never
        // retain a file or a proposed description in the catalogue.
        const { preview, width, height } = result.data;
        catalogue.set(ref, { ref, preview, width, height, alt: "" });
        words.previews = JSON.stringify(Object.fromEntries(catalogue));
        jobs.delete(job.id);
        job.pending.settle({ attrs: job.edited ? { ref } : { ref, text: alt } });
        announce(words.uploaded, { file: job.file });
      } else {
        job.failed = true;
        announce(words.failed, { file: job.file, error: true, quiet: true });
      }
    }
    active = null;
    refresh(view);
  }

  function insert(view, files, place = {}) {
    if (view.isDestroyed || !files.length) return;
    const nodes = files.map((file) => {
      const id = newPendingId();
      jobs.set(id, { file, id, pending: registerPending(view, id) });
      return view.state.schema.nodes.picture.create({ rtePending: id });
    });
    insertBatch(view, nodes, place);
  }

  function validate(view) {
    let issue = null;
    view.state.doc.forEach((node, pos) => {
      if (issue || node.type.name !== "picture") return;
      const info = stateOf(node);
      if (info.state === "ready" && !info.invalid) return;
      const control = controls.get(view.nodeDOM(pos));
      issue = { control, info };
    });
    if (!issue) return true;
    const { control, info } = issue;
    const message = info.invalid ? words.required :
      info.state === "uploading" ? words.wait : words[info.state];
    announce(message, { error: true, quiet: info.state !== "uploading" });
    control?.showError(info);
    return false;
  }

  const lifecycle = new Plugin({
    props: {
      // A copied picture goes beside a selected picture. A range still
      // asks for replacement, even when it includes pictures.
      handlePaste(view, _event, slice) {
        const blocks = slice.content.content;
        if (!blocks.some((node) => node.type === view.state.schema.nodes.picture)) return false;
        const { selection, tr } = view.state;
        const gap = selection.node ? insertionGap(view.state) : null;
        if (gap === null) tr.replaceSelection(slice);
        else tr.replaceRange(gap, gap, slice);
        tr.setMeta("paste", true).setMeta("uiEvent", "paste");
        // ProseMirror may select the pasted picture or its neighbour.
        // Use the end of the replacement even when it splits a line.
        let end;
        tr.mapping.maps.at(-1)?.forEach((_from, _to, _start, stop) => { end ??= stop; });
        if (end != null) finishInsert(view, tr, end);
        return true;
      },
      handleDOMEvents: {
        paste(view, event) {
          const files = clipboardFiles(event.clipboardData);
          if (!files.length || clipboardHasWords(event.clipboardData)) return false;
          event.preventDefault();
          insert(view, files);
          return true;
        },
      },
    },
    view(view) {
      const unguard = strayDropGuard(doc, { filesOnly: true });
      refresh(view);
      return {
        update(current, previous) {
          if (current.state.doc !== previous.doc) refresh(current);
        },
        destroy() {
          unguard();
          active?.controller.abort();
          active = null;
          jobs.clear();
          incomplete.checked = false;
          announce("");
        },
      };
    },
  });

  function nodeView(node, view, getPos) {
    const control = pictureView(node, view, getPos, {
      words, requireAlt, announce, base, field,
      retry(job) {
        job.failed = false;
        refresh(view);
      },
    });
    controls.set(control.dom, control);
    return control;
  }

  return {
    nodeView,
    plugins: [pendingPlugin({ attr: "rtePending" }), lifecycle],
    pick(_state, _dispatch, view) {
      pickFile({ accept: "image/*", doc }).then((file) => {
        if (file) insert(view, [file]);
      });
      return true;
    },
    drop: { caret: true, files: (files, place) => insert(place.view, files, place) },
    validate,
  };
}
