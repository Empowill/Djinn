import test from "node:test";
import assert from "node:assert/strict";
import { bundle } from "./bundle.mjs";

const { createDraft } = await bundle(
  "instruction-draft",
  `export { createDraft } from "@/src/instruction-draft.ts";`,
);

test("an in-flight draft cannot submit twice; a failed send keeps the text", () => {
  const draft = createDraft();
  draft.set({ text: "  Keep the complete brief\nAnd every detail  " });
  assert.equal(draft.begin(), "Keep the complete brief\nAnd every detail");
  assert.equal(draft.get().busy, true);
  assert.equal(draft.begin(), undefined);
  draft.set({ busy: false, error: "Response lost" });
  assert.equal(
    draft.get().text,
    "  Keep the complete brief\nAnd every detail  ",
  );
  assert.equal(draft.begin(), "Keep the complete brief\nAnd every detail");
  assert.equal(draft.get().error, "", "a new send clears the last error");
});

test("blank input sends nothing and drafts remain independent", () => {
  const a = createDraft();
  const b = createDraft();
  a.set({ text: "\n " });
  assert.equal(a.begin(), undefined);
  assert.equal(a.get().busy, false);
  a.set({ text: "For wish A" });
  assert.equal(b.get().text, "");
  assert.equal(a.begin(), "For wish A");
  assert.equal(b.begin(), undefined);
});

test("a key keeps its text and wakes no one, unless the pill shows something new", () => {
  const draft = createDraft();
  let heard = 0;
  draft.subscribe(() => heard++);
  draft.type("H");
  assert.equal(heard, 1, "the first letter enables Send");
  draft.type("He");
  draft.type("Hel\nlo");
  assert.equal(heard, 1);
  assert.equal(draft.get().text, "Hel\nlo", "read at once, as sent");
  draft.set({ error: "Lead stopped" });
  heard = 0;
  draft.type("Hel\nlo!");
  assert.equal(heard, 1, "a key clears the error");
  assert.equal(draft.get().error, "");
  draft.type(" ");
  assert.equal(heard, 2, "a blank box disables Send");
  assert.equal(draft.begin(), undefined);
});

test("a file pasted alone sends with a blank text", () => {
  const draft = createDraft();
  draft.set({ text: " ", files: [{ id: "1", file: {} }] });
  assert.equal(draft.begin(), "", "the files go without a word");
  assert.equal(draft.get().busy, true);
});

test("files are prepared one after the other; settled waits for those queued meanwhile; a blank text with a file being prepared can be sent", async () => {
  const draft = createDraft();
  const order = [];
  let release;
  const first = draft.after(
    () =>
      new Promise((resolve) => {
        release = () => {
          order.push("first");
          resolve();
        };
      }),
  );
  assert.equal(draft.begin(), "", "a file being prepared is something to send");
  draft.set({ busy: false });
  let settled = false;
  const waiting = draft.settled().then(() => (settled = true));
  const second = draft.after(async () => {
    order.push("second");
  });
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(order, [], "the second waits for the first");
  release();
  await Promise.all([first, second, waiting]);
  assert.deepEqual(order, ["first", "second"]);
  assert.equal(settled, true);
  assert.equal(draft.begin(), undefined, "nothing left to send");
});
