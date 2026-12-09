// Write to the Djinn (src/lead-message.tsx): the pill's box. Run with `go tool task test-ui`.
import test from "node:test";
import assert from "node:assert/strict";

import { screens, setupMockDom } from "./screens.mjs";

const { s, h } = await screens();

// W472: under load each render and layout of a key cost 3 to 5 times their time (L50), and the letters came in bursts.
// A key now goes to the draft and renders nothing: only the first letter, which enables the send button, does.
test("a key typed in the box renders nothing; Enter sends the last text typed and clears the box", async () => {
  const container = setupMockDom();
  const below = (el, out = []) => {
    for (const child of el.childNodes) {
      out.push(child);
      below(child, out);
    }
    return out;
  };
  const props = (el) =>
    el[Object.keys(el).find((k) => k.startsWith("__reactProps$"))];
  const byLabel = (label) =>
    below(container).find((el) => el.attributes?.["aria-label"] === label);
  const settle = async (ready) => {
    for (let i = 0; i < (ready ? 60 : 4); i++) {
      await s.act(() => new Promise((r) => setTimeout(r, ready ? 5 : 0)));
      if (ready) {
        try {
          if (ready()) return;
        } catch {
          // not ready yet
        }
      }
    }
  };
  const told = [];
  const transport = s.createRouterTransport(({ service }) => {
    service(s.LeadService, {
      tell: (req) => {
        told.push([req.text, req.wishId]);
        return { waiting: false };
      },
    });
  });
  const djinn = s.createDjinn(transport, 10);
  let renders = 0;
  const root = s.createRoot(container);
  try {
    await s.act(async () =>
      root.render(
        h(
          s.DjinnProvider,
          { djinn },
          h(
            s.Profiler,
            { id: "pill", onRender: () => renders++ },
            h(s.LeadMessage, {
              wishId: "w1",
              stopped: false,
              onResume: async () => {},
            }),
          ),
        ),
      ),
    );
    await s.act(async () => props(byLabel("Write to the Djinn")).onClick());
    const box = below(container).find((el) => el.nodeName === "TEXTAREA");
    assert.ok(box, "the pill opens into its box");
    const sendable = () =>
      !("disabled" in byLabel("Send to the Djinn").attributes);
    assert.equal(sendable(), false, "nothing to send yet");
    // Typed as the browser does: the box holds the text, then React hears the change.
    const type = (value) =>
      s.act(() => {
        box.value = value;
        props(box).onChange({ target: box });
      });
    await type("H");
    assert.equal(sendable(), true, "the first letter enables Send");
    const before = renders;
    for (const value of ["He", "Hel", "Hell", "Hello", "Hello\nlead"])
      await type(value);
    await settle();
    assert.equal(renders, before, "the keys after the first render nothing");
    // Enter sends what the box holds, though nothing rendered it.
    await s.act(async () =>
      props(box).onKeyDown({
        key: "Enter",
        shiftKey: false,
        nativeEvent: { isComposing: false },
        preventDefault() {},
      }),
    );
    await settle();
    assert.deepEqual(told, [["Hello\nlead", "w1"]]);
    assert.equal(box.value, "", "sent, the box is cleared");
    assert.equal(sendable(), false);
  } finally {
    s.act(() => root.unmount());
    await new Promise((r) => setTimeout(r, 30));
    for (const handle of process._getActiveHandles())
      if (handle?.constructor?.name === "MessagePort") handle.unref();
  }
});

// T70: the bubble is an acknowledgement of one sentence; it fades 2 minutes after it shows, seen, so a reload does not
// bring it back. The clock is simulated: Date and setTimeout are node:test's mock timers.
test("the lead's bubble fades 2 minutes after it shows and does not come back", async (t) => {
  const container = setupMockDom();
  const below = (el, out = []) => {
    for (const child of el.childNodes) {
      out.push(child);
      below(child, out);
    }
    return out;
  };
  // An element is never asserted equal: the message of a failure would print the whole mock tree, and hang.
  const bubbleText = () =>
    below(container).find((el) =>
      (el.attributes?.class ?? "").split(" ").includes("lead-bubble-text"),
    );
  const settle = async () => {
    for (let i = 0; i < 4; i++)
      await s.act(() => new Promise((r) => setImmediate(r)));
  };
  const mem = new Map();
  const hadStorage = Object.getOwnPropertyDescriptor(
    globalThis,
    "localStorage",
  );
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    value: {
      getItem: (k) => mem.get(k) ?? null,
      setItem: (k, v) => mem.set(k, String(v)),
      removeItem: (k) => mem.delete(k),
    },
  });
  const now = 1_700_000_000_000;
  const said = {
    id: "b1",
    wishId: "w1",
    kind: "reply",
    content: "Got it, on it.",
    position: 1n,
    createTime: { seconds: BigInt(now / 1000 - 5), nanos: 0 },
  };
  const transport = s.createRouterTransport(({ service }) => {
    service(s.BlockService, { list: () => ({ blocks: [said], total: 1 }) });
  });
  const djinn = s.createDjinn(transport, 10);
  const close = djinn.store.open("w1");
  await djinn.store.changed("w1", [s.Change.BLOCK]);
  t.mock.timers.enable({ apis: ["setTimeout", "Date"], now });
  const pill = () =>
    h(
      s.DjinnProvider,
      { djinn },
      h(s.LeadMessage, {
        wishId: "w1",
        stopped: false,
        onResume: async () => {},
      }),
    );
  let root = s.createRoot(container);
  try {
    await s.act(async () => root.render(pill()));
    await settle();
    assert.equal(
      bubbleText()?.textContent,
      "Got it, on it.",
      "the lead's reply shows in the bubble",
    );

    await s.act(async () => t.mock.timers.tick(2 * 60 * 1000 - 1000));
    await settle();
    assert.ok(bubbleText(), "a second before its 2 minutes, it still shows");

    await s.act(async () => t.mock.timers.tick(1000));
    await settle();
    assert.ok(!bubbleText(), "at 2 minutes it fades");
    assert.deepEqual(JSON.parse(mem.get("djinn-lead-say-seen")), ["b1"]);

    // A reload reads it seen: the bubble stays empty.
    await s.act(async () => root.unmount());
    root = s.createRoot(container);
    await s.act(async () => root.render(pill()));
    await settle();
    assert.ok(!bubbleText(), "a faded bubble does not come back");
  } finally {
    s.act(() => root.unmount());
    t.mock.timers.reset();
    close();
    if (hadStorage)
      Object.defineProperty(globalThis, "localStorage", hadStorage);
    else delete globalThis.localStorage;
    await new Promise((r) => setTimeout(r, 30));
    for (const handle of process._getActiveHandles())
      if (handle?.constructor?.name === "MessagePort") handle.unref();
  }
});

// L34 design A: a paste that carries files keeps each as a chip above the text, removable, within 10 files of 20 MB;
// they go with the text, or alone.
test("files pasted into the box become chips and go with the message", async () => {
  const container = setupMockDom();
  const below = (el, out = []) => {
    for (const child of el.childNodes) {
      out.push(child);
      below(child, out);
    }
    return out;
  };
  const props = (el) =>
    el[Object.keys(el).find((k) => k.startsWith("__reactProps$"))];
  const byLabel = (label) =>
    below(container).find((el) => el.attributes?.["aria-label"] === label);
  const byClass = (name) =>
    below(container).filter((el) =>
      (el.attributes?.class ?? "").split(" ").includes(name),
    );
  const settle = async (ready) => {
    for (let i = 0; i < (ready ? 60 : 4); i++) {
      await s.act(() => new Promise((r) => setTimeout(r, ready ? 5 : 0)));
      if (ready) {
        try {
          if (ready()) return;
        } catch {
          // not ready yet
        }
      }
    }
  };
  const told = [];
  const transport = s.createRouterTransport(({ service }) => {
    service(s.LeadService, {
      tell: (req) => {
        told.push({
          text: req.text,
          files: req.files.map((f) => [
            f.name,
            f.type,
            new TextDecoder().decode(f.data),
          ]),
        });
        return { waiting: false };
      },
    });
  });
  const djinn = s.createDjinn(transport, 10);
  const root = s.createRoot(container);
  try {
    await s.act(async () =>
      root.render(
        h(
          s.DjinnProvider,
          { djinn },
          h(s.LeadMessage, {
            wishId: "w2",
            stopped: false,
            onResume: async () => {},
          }),
        ),
      ),
    );
    await s.act(async () => props(byLabel("Write to the Djinn")).onClick());
    const box = below(container).find((el) => el.nodeName === "TEXTAREA");
    const big = { name: "big.bin", size: 21 * 1024 * 1024, type: "" };
    let prevented = 0;
    await s.act(async () =>
      props(box).onPaste({
        clipboardData: {
          files: [
            new File(["a log"], "notes.txt", { type: "text/plain" }),
            new File(["second"], "other.txt", { type: "text/plain" }),
            big,
          ],
        },
        preventDefault: () => prevented++,
      }),
    );
    await settle(() => byClass("lead-file").length === 2);
    assert.equal(prevented, 1, "a paste of files puts no text in the box");
    assert.equal(byClass("lead-file").length, 2, "a chip per file kept");
    assert.ok(
      below(container).some(
        (el) =>
          el.attributes?.role === "alert" &&
          [el, ...below(el)].some(
            (c) =>
              c.nodeValue?.includes("big.bin") ||
              c.textContent?.includes?.("big.bin"),
          ),
      ),
      "the file over 20 MB is left out, and said",
    );
    // A paste of text alone goes in the box as usual.
    await s.act(async () =>
      props(box).onPaste({
        clipboardData: { files: [], items: [], types: ["text/plain"] },
        preventDefault: () => prevented++,
      }),
    );
    assert.equal(prevented, 1);
    // WebKitGTK gives a screenshot's paste no type at all: the image is read from the clipboard.
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        read: async () => [
          {
            types: ["text/html", "image/png"],
            getType: async (type) => new Blob(["png"], { type }),
          },
        ],
      },
    });
    try {
      await s.act(async () =>
        props(box).onPaste({
          clipboardData: { files: [], items: [], types: [] },
          preventDefault: () => prevented++,
        }),
      );
      await settle(() => byClass("lead-file").length === 3);
    } finally {
      delete navigator.clipboard;
    }
    assert.equal(byClass("lead-file").length, 3, "the screenshot read");
    await s.act(async () =>
      props(byLabel("Remove other.txt")).onClick({ preventDefault() {} }),
    );
    assert.equal(byClass("lead-file").length, 2, "the chip removed is gone");
    assert.ok(
      !("disabled" in byLabel("Send to the Djinn").attributes),
      "a file alone can be sent",
    );
    await s.act(async () =>
      props(box).onKeyDown({
        key: "Enter",
        shiftKey: false,
        nativeEvent: { isComposing: false },
        preventDefault() {},
      }),
    );
    await settle();
    assert.deepEqual(told, [
      {
        text: "",
        files: [
          ["notes.txt", "text/plain", "a log"],
          ["image.png", "image/png", "png"],
        ],
      },
    ]);
    assert.equal(byClass("lead-file").length, 0, "sent, the chips go");
  } finally {
    s.act(() => root.unmount());
    await new Promise((r) => setTimeout(r, 30));
    for (const handle of process._getActiveHandles())
      if (handle?.constructor?.name === "MessagePort") handle.unref();
  }
});

// L143: the media driver. An image larger than the agents read gets a copy of 1568 pixels on its longer side; an image
// converted takes the name .png; a content already joined is said, not joined twice; a drag tells its images and files.
test("the media driver's rules: the agents' size, a PNG's name, a content joined once, a drag's kinds", () => {
  assert.deepEqual(s.agentSize(3136, 1000), { width: 1568, height: 500 });
  assert.deepEqual(s.agentSize(1000, 4000), { width: 392, height: 1568 });
  assert.equal(s.agentSize(1568, 900), undefined);
  assert.equal(s.pngName("scan.tiff"), "scan.png");
  assert.equal(s.pngName("image"), "image.png");
  let n = 0;
  const id = () => `t${++n}`;
  const a = new File(["a"], "a.png", { type: "image/png" });
  const b = new File(["a"], "b.png", { type: "image/png" });
  const { files, refused } = s.addFiles(
    [{ id: "k", file: a, sha: "s1" }],
    [
      { file: b, sha: "s1" },
      { file: new File(["c"], "c.txt"), sha: "s2" },
    ],
    id,
  );
  assert.deepEqual(
    files.map((f) => f.file.name),
    ["a.png", "c.txt"],
  );
  assert.equal(refused, "Already attached: b.png (same content).");
  assert.deepEqual(
    s.draggedKinds({
      items: [
        { kind: "file", type: "image/png" },
        { kind: "file", type: "image/jpeg" },
        { kind: "file", type: "text/plain" },
        { kind: "string", type: "text/uri-list" },
      ],
    }),
    { images: 2, files: 1 },
  );
});

// L143: files dragged over the folded pill open it, a veil says what a drop joins, the drop joins them; the paper clip
// joins the files chosen; the same content again is said; the row of chips counts them against the limits.
test("files dropped on the pill or chosen with the paper clip become chips, once per content", async () => {
  const container = setupMockDom();
  const below = (el, out = []) => {
    for (const child of el.childNodes) {
      out.push(child);
      below(child, out);
    }
    return out;
  };
  const props = (el) =>
    el[Object.keys(el).find((k) => k.startsWith("__reactProps$"))];
  const byLabel = (label) =>
    below(container).find((el) => el.attributes?.["aria-label"] === label);
  const byClass = (name) =>
    below(container).filter((el) =>
      (el.attributes?.class ?? "").split(" ").includes(name),
    );
  // React writes a lone string child as textContent, which the mock DOM keeps as is.
  const text = (el) =>
    [el, ...below(el)]
      .map((c) =>
        typeof c.nodeValue === "string"
          ? c.nodeValue
          : typeof c.textContent === "string"
            ? c.textContent
            : "",
      )
      .join("");
  const settle = async (ready) => {
    for (let i = 0; i < (ready ? 60 : 6); i++) {
      await s.act(() => new Promise((r) => setTimeout(r, ready ? 5 : 0)));
      if (ready) {
        try {
          if (ready()) return;
        } catch {
          // not ready yet
        }
      }
    }
  };
  const transport = s.createRouterTransport(({ service }) => {
    service(s.LeadService, { tell: () => ({ waiting: false }) });
  });
  const djinn = s.createDjinn(transport, 10);
  const root = s.createRoot(container);
  try {
    await s.act(async () =>
      root.render(
        h(
          s.DjinnProvider,
          { djinn },
          h(s.LeadMessage, {
            wishId: "w3",
            stopped: false,
            onResume: async () => {},
          }),
        ),
      ),
    );
    const pill = byClass("lead-message")[0];
    const log = new File(["a log"], "notes.txt", { type: "text/plain" });
    const drag = {
      types: ["Files"],
      items: [
        { kind: "file", type: "image/png" },
        { kind: "file", type: "text/plain" },
      ],
      files: [log, new File(["same log"], "other.txt", { type: "text/plain" })],
    };
    let prevented = 0;
    await s.act(async () =>
      props(pill).onDragEnter({
        dataTransfer: drag,
        preventDefault: () => prevented++,
      }),
    );
    assert.ok(byLabel("To the Djinn"), "the folded pill opens under the drag");
    assert.equal(byClass("lead-drop").length, 1, "a veil over the box");
    assert.match(
      text(byClass("lead-drop")[0]),
      /Drop to attach1 image · 1 file/,
    );
    await s.act(async () =>
      props(pill).onDrop({
        dataTransfer: drag,
        preventDefault: () => prevented++,
      }),
    );
    await settle(() => byClass("lead-file").length === 2);
    assert.equal(prevented, 2, "the drag and the drop are the box's");
    assert.equal(byClass("lead-drop").length, 0, "the veil goes at the drop");
    assert.equal(byClass("lead-file").length, 2, "a chip per file dropped");
    assert.equal(
      text(byClass("lead-files-count")[0]),
      "2 / 10 · up to 20 MB each",
    );
    // A drag of text alone is not the box's.
    await s.act(async () =>
      props(pill).onDragOver({
        dataTransfer: { types: ["text/plain"], items: [] },
        preventDefault: () => prevented++,
      }),
    );
    assert.equal(prevented, 2);

    // The paper clip opens the picker; the files chosen join, the same content again is said.
    const input = below(container).find(
      (el) => el.nodeName === "INPUT" && props(el)?.type === "file",
    );
    assert.ok(input, "a file picker");
    assert.ok(
      below(container).some(
        (el) =>
          el.nodeName === "BUTTON" &&
          el.attributes?.["aria-label"] === "Attach files",
      ),
      "the paper clip",
    );
    const chosen = {
      files: [new File(["a log"], "copy.txt"), new File(["new"], "new.txt")],
      value: "x",
    };
    await s.act(async () => props(input).onChange({ target: chosen }));
    await settle(() => byClass("lead-file").length === 3);
    assert.equal(
      chosen.value,
      "",
      "the picker is emptied, for the same file again",
    );
    assert.equal(byClass("lead-file").length, 3, "the new file joins");
    assert.ok(
      below(container).some(
        (el) =>
          el.attributes?.role === "alert" &&
          text(el).includes("Already attached: copy.txt (same content)."),
      ),
      "the same content is said, not joined",
    );
  } finally {
    s.act(() => root.unmount());
    await new Promise((r) => setTimeout(r, 30));
    for (const handle of process._getActiveHandles())
      if (handle?.constructor?.name === "MessagePort") handle.unref();
  }
});

// openPill renders the pill of a wish, opens it and gives its box, what reaches the lead, and how to read the page.
async function openPill(wishId) {
  const container = setupMockDom();
  const below = (el, out = []) => {
    for (const child of el.childNodes) {
      out.push(child);
      below(child, out);
    }
    return out;
  };
  const props = (el) =>
    el[Object.keys(el).find((k) => k.startsWith("__reactProps$"))];
  const byLabel = (label) =>
    below(container).find((el) => el.attributes?.["aria-label"] === label);
  const byClass = (name) =>
    below(container).filter((el) =>
      (el.attributes?.class ?? "").split(" ").includes(name),
    );
  const text = (el) =>
    [el, ...below(el)]
      .map((c) =>
        typeof c.nodeValue === "string"
          ? c.nodeValue
          : typeof c.textContent === "string"
            ? c.textContent
            : "",
      )
      .join("");
  const alerts = () =>
    below(container)
      .filter((el) => el.attributes?.role === "alert")
      .map(text);
  const settle = async (ready) => {
    for (let i = 0; i < (ready ? 60 : 6); i++) {
      await s.act(() => new Promise((r) => setTimeout(r, ready ? 5 : 0)));
      if (ready) {
        try {
          if (ready()) return;
        } catch {
          // not ready yet
        }
      }
    }
  };
  const told = [];
  const transport = s.createRouterTransport(({ service }) => {
    service(s.LeadService, {
      tell: (req) => {
        told.push({
          text: req.text,
          files: req.files.map((f) => [
            f.name,
            new TextDecoder().decode(f.data),
          ]),
        });
        return { waiting: false };
      },
    });
  });
  const root = s.createRoot(container);
  await s.act(async () =>
    root.render(
      h(
        s.DjinnProvider,
        { djinn: s.createDjinn(transport, 10) },
        h(s.LeadMessage, { wishId, stopped: false, onResume: async () => {} }),
      ),
    ),
  );
  await s.act(async () => props(byLabel("Write to the Djinn")).onClick());
  const box = below(container).find((el) => el.nodeName === "TEXTAREA");
  return {
    box,
    props,
    byClass,
    alerts,
    settle,
    told,
    async close() {
      s.act(() => root.unmount());
      await new Promise((r) => setTimeout(r, 30));
      for (const handle of process._getActiveHandles())
        if (handle?.constructor?.name === "MessagePort") handle.unref();
    },
  };
}

// PR #59: a screenshot still read from the clipboard when Enter is pressed goes with the text, not lost once it joins.
test("a file still being prepared goes with the text sent at once", async () => {
  const pill = await openPill("w3");
  const { box, props, settle, told } = pill;
  try {
    await s.act(() => {
      box.value = "Look";
      props(box).onChange({ target: box });
    });
    // WebKitGTK's screenshot paste: the clipboard answers once Enter is pressed.
    let answer;
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        read: () =>
          new Promise((resolve) => {
            answer = () =>
              resolve([
                {
                  types: ["image/png"],
                  getType: async (type) => new Blob(["png"], { type }),
                },
              ]);
          }),
      },
    });
    try {
      await s.act(async () =>
        props(box).onPaste({
          clipboardData: { files: [], items: [], types: [] },
          preventDefault() {},
        }),
      );
      await s.act(async () =>
        props(box).onKeyDown({
          key: "Enter",
          shiftKey: false,
          nativeEvent: { isComposing: false },
          preventDefault() {},
        }),
      );
      await settle();
      assert.deepEqual(told, [], "the send waits for the screenshot");
      answer();
      await settle(() => told.length > 0);
    } finally {
      delete navigator.clipboard;
    }
    assert.deepEqual(told, [{ text: "Look", files: [["image.png", "png"]] }]);
    assert.equal(pill.byClass("lead-file").length, 0, "sent, no chip is left");
  } finally {
    await pill.close();
  }
});

// PR #59: a paste of more files than the places left prepares them one at a time and reads none of those it leaves
// out, so a large drop decodes no image it refuses.
test("files past the limit are never read, and those joined are prepared one at a time", async () => {
  const pill = await openPill("w4");
  const { box, props, settle } = pill;
  try {
    let reads = 0;
    let reading = 0;
    let most = 0;
    const files = Array.from({ length: 12 }, (_, i) => {
      const file = new File([`log ${i + 1}`], `log${i + 1}.txt`, {
        type: "text/plain",
      });
      const read = file.arrayBuffer.bind(file);
      file.arrayBuffer = async () => {
        reads++;
        most = Math.max(most, ++reading);
        await new Promise((r) => setTimeout(r, 0));
        reading--;
        return read();
      };
      return file;
    });
    await s.act(async () =>
      props(box).onPaste({ clipboardData: { files }, preventDefault() {} }),
    );
    await settle(() => pill.byClass("lead-file").length === 10);
    assert.equal(pill.byClass("lead-file").length, 10, "ten chips");
    assert.equal(reads, 10, "the two left out are never read");
    assert.equal(most, 1, "one file prepared at a time");
    assert.ok(
      pill
        .alerts()
        .some((a) =>
          a.includes(
            "Up to 10 files per message, left out: log11.txt, log12.txt.",
          ),
        ),
      "the files left out are said",
    );
  } finally {
    await pill.close();
  }
});
