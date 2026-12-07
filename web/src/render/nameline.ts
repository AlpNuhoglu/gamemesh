// The line "Playing as <name>" on the searching and match-end screens, and
// the field it turns into (nameeditor.ts holds the state). Plain DOM, styled
// by class only: the page's Content-Security-Policy allows no inline style.
//
// The field's text is 16 px or more (style.css): iOS zooms into a focused
// field with smaller text, even with user-scalable=no.

import type { EditorPhase } from "./nameeditor";

export interface NameLineView {
  name: string;
  /** editable: the change control is offered (out of a match only). */
  editable: boolean;
  phase: EditorPhase;
  draft: string;
  error: string;
}

function make<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  e.className = cls;
  return e;
}

export class NameLine {
  readonly el: HTMLDivElement;
  onEdit: () => void = () => {};
  onInput: (text: string) => void = () => {};
  onSave: () => void = () => {};
  onCancel: () => void = () => {};

  private readonly line: HTMLParagraphElement;
  private readonly nameEl: HTMLSpanElement;
  private readonly edit: HTMLButtonElement;
  private readonly form: HTMLFormElement;
  private readonly field: HTMLInputElement;
  private readonly save: HTMLButtonElement;
  private readonly cancel: HTMLButtonElement;
  private readonly error: HTMLParagraphElement;
  private shownPhase: EditorPhase = "closed";

  constructor() {
    this.el = make("div", "name-line");

    this.line = make("p", "me-line");
    this.nameEl = make("span", "me-name");
    this.edit = make("button", "name-edit");
    this.edit.type = "button";
    this.edit.textContent = "change";
    this.edit.setAttribute("aria-label", "Change your name");
    this.edit.addEventListener("click", () => this.onEdit());
    this.line.append("Playing as ", this.nameEl, this.edit);

    this.form = make("form", "name-form");
    this.form.noValidate = true;
    this.field = make("input", "name-field");
    this.field.type = "text";
    this.field.setAttribute("aria-label", "Your name");
    this.field.autocomplete = "off";
    this.field.spellcheck = false;
    this.field.setAttribute("autocapitalize", "off");
    this.field.setAttribute("autocorrect", "off");
    this.field.setAttribute("enterkeyhint", "done");
    this.field.addEventListener("input", () => this.onInput(this.field.value));
    this.save = make("button", "name-save");
    this.save.type = "submit";
    this.cancel = make("button", "name-cancel");
    this.cancel.type = "button";
    this.cancel.textContent = "Cancel";
    this.cancel.addEventListener("click", () => this.onCancel());
    this.form.append(this.field, this.save, this.cancel);
    // Enter in the field submits the form: it saves, and never reaches the
    // "Play again" button. The form is never really submitted.
    this.form.addEventListener("submit", (e) => {
      e.preventDefault();
      this.onSave();
    });
    this.form.addEventListener("keydown", (e) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      this.onCancel();
    });

    this.error = make("p", "name-error");
    this.error.setAttribute("role", "alert");

    this.el.append(this.line, this.form, this.error);
  }

  render(v: NameLineView): void {
    if (this.nameEl.textContent !== v.name) this.nameEl.textContent = v.name;
    const open = v.phase !== "closed";
    this.line.hidden = open;
    this.edit.hidden = !v.editable;
    this.form.hidden = !open;
    if (open) {
      if (this.field.value !== v.draft) this.field.value = v.draft;
      this.field.readOnly = v.phase !== "editing";
      this.save.disabled = v.phase !== "editing";
      const label = v.phase === "editing" ? "Save" : "Saving…";
      if (this.save.textContent !== label) this.save.textContent = label;
      this.cancel.disabled = v.phase === "sending";
    }
    if (this.error.textContent !== v.error) this.error.textContent = v.error;
    this.error.hidden = v.error === "";
    // Focused on opening, in the same call as the tap that opened it: a
    // phone shows its keyboard only for a focus inside the gesture.
    if (this.shownPhase === "closed" && open) {
      this.field.focus();
      this.field.select();
    }
    this.shownPhase = v.phase;
  }
}
