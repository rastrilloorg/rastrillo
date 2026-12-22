// The build input for static/prosemirror/prosemirror.js — never served.
// Named exports only, so esbuild drops what nothing here names; add a name
// when an rte module needs one, then re-run ../vendor-prosemirror.sh.
export { Schema, Node, Mark, Fragment, Slice, DOMParser, DOMSerializer } from "prosemirror-model";
export { EditorState, Plugin, PluginKey, Selection, TextSelection, NodeSelection, AllSelection } from "prosemirror-state";
export { EditorView, Decoration, DecorationSet } from "prosemirror-view";
export { Transform, ReplaceStep, canSplit, findWrapping, liftTarget } from "prosemirror-transform";
export { baseKeymap, chainCommands, toggleMark, setBlockType, splitBlock, deleteSelection, joinBackward, joinForward, selectAll, exitCode, createParagraphNear, liftEmptyBlock } from "prosemirror-commands";
export { keymap, keydownHandler } from "prosemirror-keymap";
export { history, undo, redo, undoDepth, redoDepth, closeHistory } from "prosemirror-history";
export { gapCursor, GapCursor } from "prosemirror-gapcursor";
export { dropCursor } from "prosemirror-dropcursor";
