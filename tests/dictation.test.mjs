// Dictation in the free-text fields (src/dictation.tsx, src/data/dictation.ts, T168): Space in an empty field starts
// it and only there, the partial shows grey over the field and the final is written into it, Space, Escape or another
// key end it; the eye holds its microphone. Run with `go tool task test-ui`.
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

import { bundle } from "./bundle.mjs";
import { setupMockDom } from "./screens.mjs";

const s = await bundle(
  "dictation",
  `export { createElement, act, useRef } from "react";
export { createRoot } from "react-dom/client";
export { DjinnProvider } from "@/src/data/djinn.tsx";
export { TextField, TextLine, useTyped, hasText } from "@/src/text-field.tsx";
export { DictateButton, resetDictation } from "@/src/dictation.tsx";
export { eyeDictation } from "@/src/djinn-eye.tsx";
export { clipTo, dictationKey, insertSaid, joinFinal, levelBars, meterOf, percentOf, METER_SPEECH } from "@/src/data/dictation.ts";
export { dropsMicrophone, eyeTarget, DICTATION_PERCH } from "@/src/data/eye.ts";
export { DictationEventKind } from "@/gen/ts/dictation/v1/dictation_pb.ts";`,
);
const h = s.createElement;
const K = s.DictationEventKind;

test("dictationKey: Space starts only in an empty field, and only a plain Space", () => {
  const space = { key: " " };
  assert.equal(s.dictationKey(space, "", "idle", true), "start");
  assert.equal(s.dictationKey(space, "a", "idle", true), "none");
  assert.equal(s.dictationKey(space, " ", "idle", true), "none");
  assert.equal(
    s.dictationKey(space, "", "idle", false),
    "none",
    "a field that cannot dictate types it",
  );
  for (const mod of ["ctrlKey", "altKey", "metaKey", "shiftKey", "isComposing"])
    assert.equal(
      s.dictationKey({ key: " ", [mod]: true }, "", "idle", true),
      "none",
      mod,
    );
  assert.equal(s.dictationKey({ key: "a" }, "", "idle", true), "none");
  assert.equal(s.dictationKey({ key: "Escape" }, "", "idle", true), "none");
  assert.equal(
    s.dictationKey(space, "", "failed", true),
    "start",
    "after a failure, Space tries again",
  );
});

test("dictationKey: while it runs, Space and Escape stop it, another key cancels it, a modifier alone does nothing", () => {
  for (const phase of ["checking", "listening", "stopping", "installing"]) {
    assert.equal(
      s.dictationKey({ key: " " }, "some text", phase, true),
      "stop",
      phase,
    );
    assert.equal(
      s.dictationKey({ key: "Escape" }, "", phase, true),
      "stop",
      phase,
    );
    assert.equal(
      s.dictationKey({ key: "a" }, "", phase, true),
      "cancel",
      phase,
    );
    assert.equal(
      s.dictationKey({ key: "Enter" }, "", phase, true),
      "cancel",
      phase,
    );
    assert.equal(
      s.dictationKey({ key: "Shift" }, "", phase, true),
      "none",
      phase,
    );
  }
  assert.equal(
    s.dictationKey({ key: " " }, "", "absent", true),
    "install",
    "Space downloads an absent model",
  );
  assert.equal(s.dictationKey({ key: "Escape" }, "", "absent", true), "stop");
});

test("joinFinal joins the words to the text with one space", () => {
  assert.equal(s.joinFinal("", "Hello."), "Hello.");
  assert.equal(s.joinFinal("Hello.", " Again. "), "Hello. Again.");
  assert.equal(s.joinFinal("Hello. ", "Again."), "Hello. Again.");
  assert.equal(s.joinFinal("Line\n", "next"), "Line\nnext");
  assert.equal(s.joinFinal("Hello.", ""), "Hello.", "an empty final is noise");
  assert.equal(s.percentOf(50n, 200n), 25);
  assert.equal(s.percentOf(5n, 0n), 0);
});

test("clipTo cuts dictated text to the field's limit, never through a character", () => {
  assert.equal(s.clipTo("Hello.", undefined), "Hello.");
  assert.equal(s.clipTo("Hello.", -1), "Hello.", "no maxLength attribute");
  assert.equal(s.clipTo("Hello.", 6), "Hello.");
  assert.equal(s.clipTo("Hello. Again.", 6), "Hello.");
  assert.equal(
    s.clipTo("ab\u{1F600}", 3),
    "ab",
    "a surrogate pair is not split",
  );
  assert.equal(s.clipTo("Hello.", 0), "");
});

test("eyeTarget: a field that dictates holds the eye with its microphone, at its place or by the field", () => {
  const base = {
    presence: "alive",
    live: true,
    blocking: false,
    needs: false,
    dictating: true,
  };
  assert.deepEqual(
    s.eyeTarget({
      ...base,
      perches: new Set(["home", "pill", "q:1", s.DICTATION_PERCH]),
      focus: "q:1",
    }),
    { perch: "q:1", mood: "dictating", shine: false },
  );
  assert.deepEqual(
    s.eyeTarget({
      ...base,
      perches: new Set(["home", "pill", s.DICTATION_PERCH]),
    }),
    { perch: s.DICTATION_PERCH, mood: "dictating", shine: false },
  );
  assert.equal(
    s.eyeTarget({
      ...base,
      presence: "discreet",
      perches: new Set(["home", s.DICTATION_PERCH]),
    }).mood,
    "dictating",
    "discreet, it holds it home",
  );
  assert.equal(
    s.eyeTarget({
      ...base,
      dictating: false,
      perches: new Set(["home", s.DICTATION_PERCH]),
    }).perch,
    "home",
  );
});

// fakeDictation is DictationService as the window calls it: send pushes an event to the open Start stream, close
// ends it; stop ends it after an optional last final.
function fakeDictation({
  installed = true,
  supported = true,
  microphone = "pw-record",
  loaded = false,
} = {}) {
  const calls = [];
  let queue = [];
  let closed = false;
  let wake;
  const poke = () => {
    wake?.();
    wake = undefined;
  };
  const installDone = { resolve: undefined };
  const fake = {
    calls,
    lastFinal: undefined,
    status: async () => {
      calls.push("status");
      return { installed, supported, microphone, activeField: "", loaded };
    },
    prepare: async () => {
      calls.push("prepare");
      return { loaded };
    },
    install: async function* () {
      calls.push("install");
      yield { doneBytes: 1n, totalBytes: 4n };
      await new Promise((resolve) => (installDone.resolve = resolve));
      installed = true;
      yield { doneBytes: 4n, totalBytes: 4n };
    },
    close: () => {
      closed = true;
      poke();
    },
    finishInstall: () => installDone.resolve?.(),
    start: async function* (req, { signal }) {
      calls.push(`start ${req.field}`);
      queue = [{ kind: K.LISTENING }];
      closed = false;
      signal.addEventListener?.("abort", poke);
      for (;;) {
        if (signal.aborted)
          throw Object.assign(new Error("aborted"), { name: "AbortError" });
        if (queue.length) {
          yield queue.shift();
          continue;
        }
        if (closed) return;
        await new Promise((resolve) => (wake = resolve));
      }
    },
    stop: async (req) => {
      calls.push(`stop ${req.field}`);
      if (fake.lastFinal !== undefined)
        queue.push({
          kind: K.FINAL,
          utterance: fake.utterance,
          text: fake.lastFinal,
        });
      closed = true;
      poke();
      return { stopped: true };
    },
    // The utterance of the last event sent: the last final, at stop, is its.
    utterance: 0,
    send: (event) => {
      fake.utterance = event.utterance ?? fake.utterance;
      queue.push(event);
      poke();
    },
  };
  return fake;
}

const below = (el, out = []) => {
  for (const child of el.childNodes ?? []) {
    out.push(child);
    below(child, out);
  }
  return out;
};
const props = (el) =>
  el[Object.keys(el).find((k) => k.startsWith("__reactProps$"))];
// A lone string child is set as the element's textContent; others are text nodes.
const textOf = (el) =>
  [el, ...below(el)]
    .map((n) =>
      n.nodeType === 3
        ? (n.nodeValue ?? n.data)
        : typeof n.textContent === "string"
          ? n.textContent
          : "",
    )
    .join("");
const settle = () =>
  s.act(() => new Promise((resolve) => setTimeout(resolve, 5)));

// mount renders a field inside a Djinn whose DictationService is fake, its owner keeping its text in useTyped.
async function mount(fake, field = s.TextField, fieldProps = {}) {
  s.resetDictation();
  const container = setupMockDom();
  // The window's listeners, for a click anywhere.
  const listeners = new Map();
  globalThis.addEventListener = (type, fn) => {
    if (!listeners.has(type)) listeners.set(type, new Set());
    listeners.get(type).add(fn);
  };
  globalThis.removeEventListener = (type, fn) =>
    listeners.get(type)?.delete(fn);
  // The ghost is a portal into the body: its elements are made from the body's document.
  globalThis.document.body.ownerDocument = globalThis.document;
  const seen = { typed: undefined, ownKeys: [] };
  function Owner() {
    const typed = s.useTyped(s.hasText);
    seen.typed = typed;
    const ref = s.useRef(null);
    return h(
      "div",
      null,
      h(field, {
        ...fieldProps,
        fieldRef: ref,
        text: typed.text,
        onText: typed.type,
        onKeyDown: (event) => seen.ownKeys.push(event.key),
      }),
      h(s.DictateButton, { field: ref }),
    );
  }
  const djinn = {
    store: { start: () => () => {} },
    clients: { dictation: fake },
  };
  const root = s.createRoot(container);
  await s.act(async () => root.render(h(s.DjinnProvider, { djinn }, h(Owner))));
  const el = below(container).find(
    (n) => n.nodeName === (field === s.TextLine ? "INPUT" : "TEXTAREA"),
  );
  const press = async (key) => {
    const event = {
      key,
      prevented: false,
      preventDefault() {
        this.prevented = true;
      },
      stopPropagation() {},
      nativeEvent: {},
    };
    await s.act(async () => props(el).onKeyDown(event));
    await settle();
    return event.prevented;
  };
  const focus = () => s.act(async () => props(el).onFocus?.({ target: el }));
  const type = (value) =>
    s.act(() => {
      el.value = value;
      props(el).onChange({ target: el });
    });
  const ghost = (cls) =>
    below(globalThis.document.body).find((n) =>
      String(n.attributes?.class ?? "")
        .split(" ")
        .includes(cls),
    );
  const button = () => below(container).find((n) => n.nodeName === "BUTTON");
  // click is a pointer down anywhere, or on target, then what the clicked button does.
  const click = async (then = () => {}, target = undefined) => {
    await s.act(async () => {
      for (const fn of [...(listeners.get("pointerdown") ?? [])])
        fn({ target });
      then();
    });
    await settle();
  };
  const end = async () => {
    s.act(() => root.unmount());
    await new Promise((r) => setTimeout(r, 30));
    for (const handle of process._getActiveHandles())
      if (handle?.constructor?.name === "MessagePort") handle.unref();
  };
  return { el, seen, press, type, focus, ghost, button, click, end };
}

for (const [name, field] of [
  ["TextField", () => s.TextField],
  ["TextLine", () => s.TextLine],
])
  test(`${name}: Space in a field with text types a space; in an empty one it dictates, partial grey then final written`, async () => {
    const fake = fakeDictation();
    const m = await mount(fake, field());
    try {
      await m.type("Hi");
      assert.equal(await m.press(" "), false, "Space with text types");
      assert.deepEqual(fake.calls, []);
      assert.deepEqual(m.seen.ownKeys, [" "], "the owner hears it");
      await m.type("");

      assert.equal(
        await m.press(" "),
        true,
        "Space in the empty field is taken",
      );
      assert.ok(fake.calls.includes("status"));
      assert.ok(fake.calls.some((c) => c.startsWith("start ")));
      assert.equal(
        m.seen.ownKeys.length,
        1,
        "the owner never hears the Space taken",
      );
      assert.ok(m.ghost("dictation-listening"), "it says it listens");
      assert.ok(m.ghost("djinn-eye-perch"), "the eye's place by the field");

      fake.send({ kind: K.PARTIAL, utterance: 0, text: "hello wor" });
      await settle();
      assert.equal(
        textOf(m.ghost("dictation-partial")),
        "hello wor",
        "the partial shows grey",
      );
      assert.equal(m.el.value, "", "a partial is not written into the field");
      assert.equal(m.ghost("dictation-listening"), undefined);

      fake.send({ kind: K.FINAL, utterance: 0, text: "Hello world." });
      await settle();
      assert.equal(m.el.value, "Hello world.", "the final is written, white");
      assert.equal(
        m.seen.typed.read(),
        "Hello world.",
        "its owner hears it as typed",
      );
      assert.equal(m.ghost("dictation-partial"), undefined);
      assert.equal(
        textOf(m.ghost("dictation-said")),
        "Hello world.",
        "the ghost's copy holds it, invisible",
      );

      fake.send({ kind: K.PARTIAL, utterance: 1, text: "aga" });
      await settle();
      assert.equal(
        textOf(m.ghost("dictation-partial")),
        " aga",
        "past a space",
      );

      fake.lastFinal = "Again.";
      assert.equal(
        await m.press(" "),
        true,
        "Space again stops, typing nothing",
      );
      await settle();
      assert.ok(fake.calls.some((c) => c.startsWith("stop ")));
      assert.equal(
        m.el.value,
        "Hello world. Again.",
        "the utterance under way gets its final",
      );
      assert.equal(
        m.ghost("dictation-ghost"),
        undefined,
        "ended, the ghost goes",
      );

      assert.equal(
        await m.press(" "),
        false,
        "the field holds text: Space types again",
      );
    } finally {
      await m.end();
    }
  });

test("levelBars and meterOf: a quiet room lights no bar, a voice two to four, speech is told apart", () => {
  assert.equal(s.levelBars(0), 0, "no sound at all");
  assert.equal(s.levelBars(Number.NaN), 0);
  assert.equal(s.levelBars(0.0007), 0, "a quiet room's noise, -63 dB");
  assert.equal(
    s.levelBars(0.005),
    2,
    "a voice at a laptop's microphone, -46 dB",
  );
  assert.equal(s.levelBars(0.014), 4, "-37 dB");
  assert.equal(s.levelBars(0.5), 5, "loud");
  assert.equal(s.meterOf(0.005, false), 2);
  assert.equal(s.meterOf(0.005, true), 2 + s.METER_SPEECH);
  assert.equal(s.meterOf(0, true), 0, "no sound is never speech");
});

// The meter's lit bars, and whether it shows speech.
const meterOf = (m) => {
  const meter = m.ghost("dictation-meter");
  if (!meter) return undefined;
  return {
    lit: Number(meter.attributes?.["data-lit"]),
    speech: meter.attributes?.["data-speech"] !== undefined,
  };
};

test("the meter shows the sound the microphone hears while it listens, dark when none comes (W1932)", async () => {
  const fake = fakeDictation();
  const m = await mount(fake);
  try {
    assert.equal(await m.press(" "), true);
    assert.deepEqual(meterOf(m), { lit: 0, speech: false }, "dark at first");

    fake.send({ kind: K.LEVEL, level: 0.01, speech: false });
    await settle();
    assert.deepEqual(meterOf(m), { lit: 3, speech: false }, "noise");
    fake.send({ kind: K.LEVEL, level: 0.05, speech: true });
    await settle();
    assert.deepEqual(
      meterOf(m),
      { lit: 5, speech: true },
      "a voice heard as speech",
    );
    fake.send({ kind: K.LEVEL, level: 0, speech: false });
    await settle();
    assert.deepEqual(
      meterOf(m),
      { lit: 0, speech: false },
      "no sound came: dark again",
    );

    fake.send({ kind: K.LEVEL, level: 0.05, speech: true });
    await settle();
    assert.equal(await m.press(" "), true, "Space stops");
    await settle();
    assert.equal(meterOf(m), undefined, "ended, the meter goes");
  } finally {
    await m.end();
  }
});

test("until its speech model is loaded, the field says it loads; then that it listens (W1932)", async () => {
  const en = JSON.parse(
    readFileSync(new URL("../locales/en.json", import.meta.url), "utf8"),
  );
  const fake = fakeDictation();
  const m = await mount(fake);
  try {
    assert.equal(await m.press(" "), true);
    assert.equal(
      textOf(m.ghost("dictation-listening")),
      en["dictation.loading"],
    );
    fake.send({ kind: K.READY });
    await settle();
    assert.equal(
      textOf(m.ghost("dictation-listening")),
      en["dictation.listening"],
    );
  } finally {
    await m.end();
  }
});

test("an empty field that gets the focus has the speech model loaded ahead, once a while (W1946)", async () => {
  for (const [name, field] of [
    ["TextField", s.TextField],
    ["TextLine", s.TextLine],
  ]) {
    const fake = fakeDictation();
    const m = await mount(fake, field);
    try {
      await m.focus();
      assert.deepEqual(fake.calls, ["prepare"], `${name}: the focus asks`);
      await m.focus();
      assert.deepEqual(
        fake.calls,
        ["prepare"],
        `${name}: djinn up keeps it loaded, a second focus does not ask again`,
      );
    } finally {
      await m.end();
    }
  }
  const fake = fakeDictation();
  const m = await mount(fake);
  try {
    await m.type("Some text");
    await m.focus();
    assert.deepEqual(fake.calls, [], "a field with text does not dictate");
  } finally {
    await m.end();
  }
});

test("the eye's microphone stays unlit while the speech model loads, lit once ready or loaded ahead (W1946)", async () => {
  const en = JSON.parse(
    readFileSync(new URL("../locales/en.json", import.meta.url), "utf8"),
  );
  const fake = fakeDictation();
  const m = await mount(fake);
  try {
    assert.equal(await m.press(" "), true);
    assert.equal(s.eyeDictation(), "loading");
    fake.send({ kind: K.READY });
    await settle();
    assert.equal(s.eyeDictation(), "listening");
    assert.equal(await m.press(" "), true, "Space stops");
    await settle();
    assert.equal(s.eyeDictation(), "none");
  } finally {
    await m.end();
  }
  const ahead = fakeDictation({ loaded: true });
  const n = await mount(ahead);
  try {
    assert.equal(await n.press(" "), true);
    assert.equal(s.eyeDictation(), "listening", "loaded ahead: lit at once");
    assert.equal(
      textOf(n.ghost("dictation-listening")),
      en["dictation.listening"],
      "loaded ahead, the field never says it loads",
    );
  } finally {
    await n.end();
  }
  const css = readFileSync(
    new URL("../src/djinn-eye.css", import.meta.url),
    "utf8",
  );
  assert.match(
    css,
    /\.djinn-eye\[data-mood="dictating"\]\[data-loading\] \.djinn-eye-mic-waves,[^{]*\{\s*animation: none;\s*opacity: 0;/,
    "its waves are still while it loads",
  );
  assert.deepEqual(
    s.eyeTarget({
      presence: "alive",
      live: true,
      blocking: false,
      needs: false,
      dictating: true,
      dictationLoading: true,
      perches: new Set(["home", s.DICTATION_PERCH]),
    }),
    {
      perch: s.DICTATION_PERCH,
      mood: "dictating",
      shine: false,
      loading: true,
    },
  );
});

test("a dictating field's placeholder hides under the words heard, whatever its own rules (W1932)", () => {
  const css = (name) =>
    readFileSync(new URL(`../src/${name}`, import.meta.url), "utf8");
  // The message to the Djinn colors its placeholder with a rule more specific than dictation's: only !important wins.
  assert.match(
    css("dictation.css"),
    /\[data-dictating\]::placeholder\s*\{\s*color:\s*transparent\s*!important;/,
  );
  assert.match(
    css("instruction.css"),
    /\.workspace-action \.workspace-action-editor textarea::placeholder/,
    "the rule it must win over",
  );
  // A new wish's placeholder plays in an element of its own, over the field.
  assert.match(
    css("wish.css"),
    /\.wish-composer:has\(> \[data-dictating\]\) \.wish-composer-placeholder\s*\{\s*visibility:\s*hidden;/,
  );
});

// The grey words wrote under the field without growing it: only their final, written white, did, and the end of a
// sentence heard looked cut (W1940). The field fits its text and the words shown after it, as if typed.
test("a TextField grows with the grey words heard, and fits its own text again once they are replaced or dropped", async () => {
  const fake = fakeDictation();
  const m = await mount(fake);
  // One line of text is 20 px high; the words of a long partial take three lines.
  const lines = (text) => (text.length > 20 ? 60 : 20);
  let height = "";
  Object.defineProperty(m.el.style, "height", {
    get: () => height,
    set: (v) => {
      height = v;
    },
  });
  Object.defineProperty(m.el, "scrollHeight", {
    get: () => lines(m.el.value),
  });
  m.el.getBoundingClientRect = () => ({
    left: 0,
    top: 0,
    width: 300,
    height: Number.parseFloat(height) || 0,
  });
  const long = "a long sentence the engine still hears";
  try {
    assert.equal(await m.press(" "), true);
    const mirror = m.ghost("dictation-mirror");
    assert.ok(mirror, "it listens, a copy of the field over it");
    Object.defineProperty(mirror, "scrollHeight", {
      get: () => lines(textOf(mirror)),
    });

    fake.send({ kind: K.PARTIAL, utterance: 0, text: long });
    await settle();
    assert.equal(textOf(m.ghost("dictation-partial")), long);
    assert.equal(m.el.value, "", "the partial is not written");
    assert.equal(height, "60px", "the field grows with the grey words");
    assert.equal(
      m.ghost("dictation-ghost").style.height,
      "60px",
      "the ghost, placed again, covers the grown field",
    );
    assert.equal(
      mirror.style.height,
      undefined,
      "measured, the copy is laid as tall as the field again",
    );

    fake.send({ kind: K.PARTIAL, utterance: 0, text: "short" });
    await settle();
    assert.equal(height, "20px", "a shorter partial shrinks it back");

    fake.send({ kind: K.PARTIAL, utterance: 0, text: long });
    await settle();
    assert.equal(height, "60px");
    fake.send({ kind: K.FINAL, utterance: 0, text: "Done." });
    await settle();
    assert.equal(m.el.value, "Done.");
    assert.equal(height, "20px", "its final in, the field fits its text");

    fake.send({ kind: K.PARTIAL, utterance: 1, text: long });
    await settle();
    assert.equal(height, "60px");
    assert.equal(await m.press("x"), false, "another key cancels it");
    await settle();
    assert.equal(m.ghost("dictation-ghost"), undefined);
    assert.equal(height, "20px", "the words dropped leave no height behind");
  } finally {
    await m.end();
  }
});

test("Escape stops the dictation and never reaches the owner; another key cancels it and does", async () => {
  const fake = fakeDictation();
  const m = await mount(fake);
  try {
    assert.equal(await m.press(" "), true);
    fake.lastFinal = "Kept.";
    assert.equal(await m.press("Escape"), true);
    await settle();
    assert.deepEqual(m.seen.ownKeys, [], "Escape closed nothing else");
    assert.equal(m.el.value, "Kept.");

    await m.type("");
    assert.equal(await m.press(" "), true);
    fake.send({ kind: K.PARTIAL, utterance: 0, text: "lost" });
    await settle();
    fake.lastFinal = "Lost.";
    assert.equal(
      await m.press("Enter"),
      false,
      "another key goes on to the field",
    );
    await settle();
    assert.deepEqual(m.seen.ownKeys, ["Enter"]);
    assert.equal(m.el.value, "", "what it heard after is not written");
    assert.equal(m.ghost("dictation-ghost"), undefined);
  } finally {
    await m.end();
  }
});

// What the native window does (measured, W1949): another window in front sends the field a blur; a hidden window keeps
// the page's focus and sends none, only a visibilitychange.
for (const [name, lose] of [
  ["losing the focus", (on) => on.blur({})],
  [
    "hidden with its focus kept",
    (on) => {
      globalThis.document.hidden = true;
      on.visibilitychange({});
    },
  ],
])
  test(`the window ${name} closes the microphone, the words still grey settled into the field (W1949)`, async () => {
    const fake = fakeDictation({ loaded: true });
    const m = await mount(fake);
    const on = {};
    const listen = (type, fn) => (on[type] = fn);
    const forget = (type) => delete on[type];
    Object.assign(m.el, {
      addEventListener: listen,
      removeEventListener: forget,
    });
    Object.assign(globalThis.document, {
      addEventListener: listen,
      removeEventListener: forget,
    });
    try {
      assert.equal(await m.press(" "), true);
      fake.send({ kind: K.PARTIAL, utterance: 0, text: "half a" });
      await settle();
      on.visibilitychange?.({});
      await settle();
      assert.equal(
        fake.calls.filter((c) => c.startsWith("stop ")).length,
        0,
        "a window that shows again stops nothing",
      );
      fake.lastFinal = "Half a sentence.";
      await s.act(async () => lose(on));
      await settle();
      assert.equal(fake.calls.filter((c) => c.startsWith("stop ")).length, 1);
      assert.equal(m.el.value, "Half a sentence.");
      assert.equal(m.ghost("dictation-ghost"), undefined);
      assert.equal(s.eyeDictation(), "none");
      assert.deepEqual(Object.keys(on), [], "it listens to the window no more");
    } finally {
      globalThis.document.hidden = false;
      await m.end();
    }
  });

test("the eye puts its microphone down once the dictation ends, even held by the field it types in (W1949)", () => {
  const signals = {
    presence: "alive",
    live: true,
    blocking: false,
    needs: false,
    perches: new Set(["home", "pill", s.DICTATION_PERCH]),
  };
  const listens = s.eyeTarget({ ...signals, dictating: true });
  const ended = s.eyeTarget({ ...signals, dictating: false });
  assert.equal(s.dropsMicrophone("dictating", listens), false);
  assert.equal(s.dropsMicrophone("dictating", ended), true);
  assert.equal(
    s.dropsMicrophone("reading", ended),
    false,
    "a mood without the microphone waits for the flight, as before",
  );
});

test("a click on Send sends the words still grey, and their final is not written into the emptied field", async () => {
  const fake = fakeDictation();
  const m = await mount(fake);
  try {
    assert.equal(await m.press(" "), true);
    fake.send({ kind: K.FINAL, utterance: 0, text: "Hello." });
    fake.send({ kind: K.PARTIAL, utterance: 1, text: "send thi" });
    await settle();
    fake.lastFinal = "Send this.";
    let sent;
    // Send reads the field at once, then empties it.
    await m.click(() => {
      sent = m.seen.typed.read();
      m.seen.typed.type("");
    });
    await m.type("");
    await settle();
    assert.equal(sent, "Hello. send thi", "the grey words go with the message");
    assert.equal(
      m.el.value,
      "",
      "their final is not written into the emptied field",
    );
    assert.equal(m.ghost("dictation-ghost"), undefined, "the dictation ended");

    // A click elsewhere: the final replaces the words written grey.
    await m.type("");
    assert.equal(await m.press(" "), true);
    fake.send({ kind: K.PARTIAL, utterance: 0, text: "clik" });
    await settle();
    fake.lastFinal = "Click.";
    await m.click();
    assert.equal(m.el.value, "Click.");
  } finally {
    await m.end();
  }
});

test("two clicks while it stops write the grown partial once, never its words twice", async () => {
  const fake = fakeDictation();
  const m = await mount(fake);
  try {
    assert.equal(await m.press(" "), true);
    fake.send({ kind: K.FINAL, utterance: 0, text: "Hello." });
    fake.send({ kind: K.PARTIAL, utterance: 1, text: "send thi" });
    await settle();
    // The first click settles the partial and stops; the stream goes on until its final.
    fake.stop = async (req) => {
      fake.calls.push(`stop ${req.field}`);
      return { stopped: true };
    };
    await m.click();
    assert.equal(m.el.value, "Hello. send thi");
    fake.send({ kind: K.PARTIAL, utterance: 1, text: "send this" });
    await settle();
    await m.click();
    assert.equal(
      m.el.value,
      "Hello. send this",
      "the grown partial replaces the first",
    );
    assert.equal(m.seen.typed.read(), "Hello. send this");
    // A third click, no new partial: the field keeps what it has.
    await m.click();
    assert.equal(m.el.value, "Hello. send this");
    fake.send({ kind: K.FINAL, utterance: 1, text: "Send this." });
    await settle();
    assert.equal(
      m.el.value,
      "Hello. Send this.",
      "the final replaces the words settled",
    );
    await m.press("Escape");
  } finally {
    await m.end();
  }
});

test("dictated text keeps the field's maxLength", async () => {
  const fake = fakeDictation();
  const m = await mount(fake, s.TextField, { maxLength: 10 });
  try {
    assert.equal(await m.press(" "), true);
    fake.send({ kind: K.FINAL, utterance: 0, text: "Hello world." });
    await settle();
    assert.equal(m.el.value, "Hello worl");
    assert.equal(m.seen.typed.read(), "Hello worl", "its owner hears it cut");
    fake.send({ kind: K.FINAL, utterance: 1, text: "Again." });
    await settle();
    assert.equal(m.el.value, "Hello worl", "full, it takes no more");
    await m.press("Escape");
  } finally {
    await m.end();
  }
});

test("a model not installed is offered: Space downloads it, its progress shown, then it listens", async () => {
  const fake = fakeDictation({ installed: false });
  const m = await mount(fake);
  try {
    assert.equal(await m.press(" "), true);
    assert.match(textOf(m.ghost("dictation-note")), /700 MB/);
    assert.ok(
      !fake.calls.some((c) => c.startsWith("start ")),
      "nothing listens yet",
    );
    assert.equal(await m.press(" "), true, "Space downloads it");
    assert.deepEqual(fake.calls, ["status", "install"]);
    assert.match(textOf(m.ghost("dictation-note")), /25 %/);
    fake.finishInstall();
    await settle();
    await settle();
    assert.ok(
      fake.calls.some((c) => c.startsWith("start ")),
      "installed, it listens",
    );
    assert.equal(m.ghost("dictation-note"), undefined);
    await m.press("Escape");
  } finally {
    await m.end();
  }
});

test("a system without a speech engine says so once, then leaves Space to the field", async () => {
  const fake = fakeDictation({ supported: false });
  const m = await mount(fake);
  try {
    assert.equal(await m.press(" "), true);
    assert.match(textOf(m.ghost("dictation-note")), /does not run/);
    assert.equal(await m.press(" "), false, "Space types a space now");
    assert.deepEqual(fake.calls, ["status"]);
  } finally {
    await m.end();
  }
});

// W1969: the microphone button, left of the paper clip, dictates in the middle of a text, Space never does.
test("a click on the microphone dictates at the cursor, in place of the selection, the text around untouched; another click stops", async () => {
  const fake = fakeDictation({ loaded: true });
  const m = await mount(fake);
  const button = () => m.button();
  const clicked = async () => {
    const mouse = {
      prevented: false,
      preventDefault: () => (mouse.prevented = true),
    };
    // The window hears the pointer first: on the button, it stops nothing.
    await m.click(() => {}, { closest: () => button() });
    await s.act(async () => props(button()).onMouseDown(mouse));
    assert.ok(mouse.prevented, "the field keeps the focus");
    await s.act(async () => props(button()).onClick({}));
    await settle();
  };
  try {
    await m.type("Call them about it.");
    globalThis.document.activeElement = m.el;
    m.el.selectionStart = 5;
    m.el.selectionEnd = 9;
    m.el.setSelectionRange = (start, end) =>
      Object.assign(m.el, { selectionStart: start, selectionEnd: end });

    await clicked();
    assert.equal(button().attributes["aria-label"], "Stop dictating");
    fake.send({ kind: K.PARTIAL, utterance: 0, text: "Al" });
    await settle();
    assert.equal(m.el.value, "Call them about it.", "grey, nothing is written");
    assert.equal(textOf(m.ghost("dictation-mirror")), "Call Al about it.");
    assert.equal(textOf(m.ghost("dictation-partial")), "Al");

    fake.send({ kind: K.FINAL, utterance: 0, text: "Alex" });
    await settle();
    assert.equal(m.el.value, "Call Alex about it.");
    assert.equal(m.seen.typed.read(), "Call Alex about it.");
    assert.equal(m.el.selectionStart, 9, "the cursor follows the words");
    fake.send({ kind: K.PARTIAL, utterance: 1, text: "and" });
    await settle();
    fake.lastFinal = "and Sam";
    await clicked();
    assert.equal(m.el.value, "Call Alex and Sam about it.");
    assert.equal(m.el.selectionEnd, 17);
    assert.equal(fake.calls.filter((c) => c.startsWith("start ")).length, 1);
    assert.equal(button().attributes["aria-label"], "Dictate");
  } finally {
    globalThis.document.activeElement = undefined;
    await m.end();
  }
});

test("the microphone button says why dictation cannot run: no engine on this system, a model that does not load", async () => {
  const fake = fakeDictation({ supported: false });
  const m = await mount(fake);
  try {
    await m.type("Some text");
    globalThis.document.activeElement = m.el;
    for (const time of ["first", "second"]) {
      await s.act(async () => props(m.button()).onClick({}));
      await settle();
      assert.match(
        textOf(m.ghost("dictation-note")),
        /does not run on this system/,
        `${time} click`,
      );
    }
  } finally {
    await m.end();
  }
  const broken = fakeDictation();
  const n = await mount(broken);
  try {
    globalThis.document.activeElement = n.el;
    await s.act(async () => props(n.button()).onClick({}));
    await settle();
    broken.send({ kind: K.FAILED, utterance: -1, error: "broken model" });
    broken.close();
    await settle();
    assert.equal(
      textOf(n.ghost("dictation-note")),
      "Dictation does not work: broken model",
    );
  } finally {
    globalThis.document.activeElement = undefined;
    await n.end();
  }
});

test("insertSaid keeps the text around, one space each side, and cuts the words at the field's limit", () => {
  const at = (before, after, picked = "") => ({ before, picked, after });
  const said = (spot, text, max) => {
    const { before, after } = s.insertSaid(spot, text, max);
    return `${before}|${after}`;
  };
  assert.equal(said(at("a ", "b"), "x"), "a x| b");
  assert.equal(said(at("a", "."), "x"), "a x|.");
  assert.equal(said(at("(", ")"), "x"), "(x|)");
  assert.equal(said(at("", "b"), "long words", 6), "long| b");
  assert.equal(said(at("ab", "cd"), "x", 4), "ab|cd", "full, nothing changes");
  const picked = at("a ", " b", "old");
  assert.equal(s.insertSaid(picked, " "), picked, "noise keeps the selection");
});
