// These controls live in a non-editable block. Keep their DOM in place
// as uploads finish so an input retains its focus, selection and IME.

import { closeHistory } from "./prosemirror/prosemirror.js";
import { moveAtomTr } from "./rte-drop.js";

let nextError = 0;

export function pictureView(node, view, getPos, tools) {
  const { field, words, base, requireAlt, announce } = tools;
  const make = (name) => field.ownerDocument.createElement(name);
  const dom = make("div");
  dom.contentEditable = "false";
  dom.setAttribute("role", "group");
  const image = make("img");
  image.draggable = false;
  image.hidden = true;
  const name = make("bdi");
  const message = make("span");
  const label = make("label");
  label.append(words.description);
  const input = make("input");
  input.type = "text";
  input.autocomplete = "off";
  if (requireAlt) {
    input.setAttribute("aria-required", "true");
    const required = make("span");
    required.setAttribute("aria-hidden", "true");
    required.textContent = " *";
    label.append(required);
  }
  label.append(input);
  const error = make("small");
  error.id = field.id + "-picture-error-" + (++nextError);
  const actions = make("div");
  actions.className = "rte-picture-actions";
  dom.append(image, name, message, label, error, actions);
  let current = null;
  let failedPreview = null;

  function button(action, run) {
    const control = make("button");
    control.type = "button";
    control.dataset.pictureAction = action;
    control.textContent = words[action];
    control.addEventListener("click", run);
    actions.append(control);
    return control;
  }

  function edit(tr) {
    view.dispatch(closeHistory(tr).scrollIntoView());
    view.dispatch(closeHistory(view.state.tr));
  }

  // A move can redraw the whole block, so focus its new control using
  // the selection the move left behind, never an old DOM position.
  function move(direction) {
    const from = getPos();
    const doc = view.state.doc;
    const after = from + node.nodeSize;
    const earlier = direction === "up";
    const next = earlier ? doc.resolve(from).nodeBefore : doc.nodeAt(after);
    if (!next) return;
    const gap = earlier ? from - next.nodeSize : after + next.nodeSize;
    const tr = moveAtomTr(view.state, from, gap);
    if (!tr) return;
    edit(tr);
    const target = view.nodeDOM(view.state.selection.from);
    target?.querySelector('[data-picture-action="' + direction + '"]')?.focus();
    announce(words.moved);
  }

  const retry = button("retry", () => {
    if (failedPreview) {
      failedPreview = null;
      announce("");
      draw(current);
    } else if (current?.job?.failed) {
      tools.retry(current.job);
    } else return;
    input.focus();
  });
  const up = button("up", () => move("up"));
  const down = button("down", () => move("down"));
  const remove = button("remove", () => {
    const from = getPos();
    edit(view.state.tr.delete(from, from + node.nodeSize));
    view.focus();
    announce(words.removed);
  });

  function clearError() {
    input.removeAttribute("aria-invalid");
    input.removeAttribute("aria-describedby");
    error.textContent = "";
    error.hidden = true;
  }

  // Enter can confirm an IME candidate. Otherwise the browser would
  // activate the form's default button while the writer is editing.
  input.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && !event.isComposing) event.preventDefault();
  });

  input.addEventListener("input", (event) => {
    event.stopPropagation();
    if (current?.job) current.job.edited = true;
    const tr = view.state.tr.setNodeAttribute(getPos(), "text", input.value);
    view.dispatch(tr);
    announce("");
  });

  function draw(info) {
    current = info;
    const { state, job } = info;
    // A transient image failure belongs to this view. Only the server
    // can decide whether the draft may still use the stored reference.
    if (info.picture !== failedPreview) failedPreview = null;
    const picture = failedPreview ? null : info.picture;
    const pending = state === "uploading";
    const pos = getPos();
    const alt = node.attrs.text;
    const file = job?.file.name || "";
    dom.dataset.rtePicture = failedPreview ? "preview-failed" : state;
    dom.setAttribute("aria-label", file || alt || words.description);
    dom.setAttribute("aria-busy", String(pending));
    up.setAttribute("aria-disabled", String(pos === 0));
    down.setAttribute("aria-disabled", String(pos + node.nodeSize === view.state.doc.content.size));
    retry.hidden = !failedPreview && state !== "failed";
    name.hidden = !file;
    name.textContent = file;
    message.hidden = !!picture;
    message.textContent = failedPreview ? words.previewFailed : picture ? "" : words[state];
    image.hidden = !picture;
    if (picture) {
      image.width = picture.width;
      image.height = picture.height;
      image.alt = alt;
      const path = base + picture.preview.slice(1);
      if (image.getAttribute("src") !== path) {
        image.onerror = () => {
          if (!dom.isConnected || current.picture !== picture) return;
          failedPreview = picture;
          draw(current);
          announce(words.previewFailed, { error: true, quiet: true });
        };
        image.src = path;
      }
    } else {
      image.onerror = null;
      image.removeAttribute("src");
    }
    if (input.value !== alt) input.value = alt;
    if (!info.invalid || !error.textContent) clearError();
  }

  function showError(info) {
    if (info.invalid) {
      error.textContent = words.required;
      error.hidden = false;
      input.setAttribute("aria-invalid", "true");
      input.setAttribute("aria-describedby", error.id);
      input.focus();
    } else if (info.job?.failed) retry.focus();
    else if (!info.job) remove.focus();
  }

  return {
    dom, draw, showError,
    update(next) {
      if (next.type !== node.type) return false;
      node = next;
      return true;
    },
    // The browser must handle typing and keyboard activation inside
    // controls. The surrounding block still participates in native drags.
    stopEvent(event) {
      return !!event.target.closest?.("input,label,button") && !/^(drag|drop)/.test(event.type);
    },
    ignoreMutation: () => true,
  };
}
