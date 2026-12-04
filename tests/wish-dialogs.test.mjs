// The dialogs (src/wish-dialogs.tsx): a new project's folder, the global shortcut, a new wish, the sleep dialog. Run
// with `go tool task test-ui`.
import test from "node:test";
import assert from "node:assert/strict";

import { screens, setupMockDom } from "./screens.mjs";

const { s, h, live } = await screens();

test("the folder of a new project has a folder dialog's button only when the window has one", () => {
  const typed = s.renderToStaticMarkup(
    h(s.FolderField, { value: "/tmp/lamp", onChange() {} }),
  );
  assert.match(typed, /value="\/tmp\/lamp"/);
  assert.doesNotMatch(typed, /<button/);
  assert.doesNotMatch(typed, /Choose a folder…/);

  const native = s.renderToStaticMarkup(
    h(s.FolderField, { value: "", onChange() {}, onChoose() {} }),
  );
  assert.match(native, /<input/);
  assert.match(
    native,
    /<button type="button"[^>]*>.*Choose a folder…<\/button>/,
  );
});

test("the global shortcut is a field of the settings, disabled where djinn cannot take one", () => {
  const set = s.renderToStaticMarkup(
    h(s.ShortcutField, {
      shortcut: {
        chord: "Ctrl+Alt+Space",
        defaultChord: "Ctrl+Alt+Space",
        available: true,
        problem: "",
      },
      onSave: async () => {},
    }),
  );
  assert.match(set, /Global shortcut/);
  assert.match(set, /value="Ctrl\+Alt\+Space"/);
  assert.match(set, /Default: Ctrl\+Alt\+Space/);
  assert.doesNotMatch(set, /disabled/);
  assert.doesNotMatch(set, /Not working/);

  const refused = s.renderToStaticMarkup(
    h(s.ShortcutField, {
      shortcut: {
        chord: "Ctrl+Alt+J",
        defaultChord: "Ctrl+Alt+Space",
        available: true,
        problem: "another application holds it",
      },
      onSave: async () => {},
    }),
  );
  assert.match(refused, /Not working: another application holds it/);

  const browser = s.renderToStaticMarkup(
    h(s.ShortcutField, { shortcut: undefined, onSave: async () => {} }),
  );
  assert.match(browser, /<input[^>]*disabled=""/);
  assert.match(browser, /Only in Djinn&#x27;s window/);
});

test("MakeWish requires an active lead before a wish can be created", async () => {
  let resumed = 0;
  const page = live(s.MakeWish, {
    projects: [],
    active: 0,
    lead: undefined,
    onMade() {},
    onClose() {},
    onResumeLead: async () => {
      resumed++;
    },
  });

  // With no active lead, the creation screen shows the lead onboarding step and command.
  const withoutLeadHtml = page.html();
  assert.match(
    withoutLeadHtml,
    /No Djinn is running to receive this wish: start the Djinn first, or run djinn lead resume\./,
  );
  assert.match(withoutLeadHtml, /djinn lead resume/);
  assert.match(withoutLeadHtml, />Start the Djinn</);

  // Typing a wish keeps submission disabled until a lead is running.
  const findByProp = (pred) => {
    const found = [];
    const walk = (node) => {
      if (Array.isArray(node)) node.forEach(walk);
      else if (node && typeof node === "object" && node.props) {
        if (pred(node)) found.push(node);
        walk(node.props.children);
      }
    };
    walk(page.all("section")[0]);
    return found;
  };
  const composerNode = findByProp(
    (n) => typeof n.props.onText === "function" && "invalid" in n.props,
  )[0];
  assert.ok(composerNode, "WishComposer mounted");
  composerNode.props.onText("Build a flying carpet.");

  const submitButton = () =>
    findByProp((n) => n.props.type === "submit")[0].props;
  assert.equal(
    submitButton().disabled,
    true,
    "submit stays disabled while no lead is active",
  );

  // Starting the lead from New Wish runs the resume action, clears the warning, and unlocks submission.
  const resumeButton = page
    .all("button")
    .find((b) => b.props.children === "Start the Djinn");
  assert.ok(resumeButton, "Start the Djinn button rendered");
  resumeButton.props.onClick();
  await page.settle();
  assert.equal(resumed, 1);
  assert.doesNotMatch(page.html(), /No Djinn is running to receive this wish/);
  assert.equal(
    submitButton().disabled,
    false,
    "submit is enabled once the lead is started",
  );

  // When a lead is already active, no lead warning is shown and submission is enabled as soon as a prompt is typed.
  const activePage = live(s.MakeWish, {
    projects: [],
    active: 0,
    lead: {
      provider: s.Provider.CLAUDE_CODE,
      sessionId: "lead-session",
      directory: "/workspace/lamp",
    },
    onMade() {},
    onClose() {},
  });
  assert.doesNotMatch(
    activePage.html(),
    /No Djinn is running to receive this wish/,
  );
  assert.doesNotMatch(activePage.html(), /djinn lead resume/);

  // When the lead has exited with an error, MakeWish surfaces the exit trouble and blocks submission.
  const exitedPage = live(s.MakeWish, {
    projects: [],
    active: 0,
    lead: {
      provider: s.Provider.CLAUDE_CODE,
      sessionId: "lead-session",
      directory: "/workspace/lamp",
    },
    leadExit: { code: 1 },
    onMade() {},
    onClose() {},
  });
  assert.match(exitedPage.html(), /The Djinn ended \(code 1\)/);
  assert.match(exitedPage.html(), /djinn lead resume/);
});

// W567: the new wish kept its request in its state, and rendered the whole page at each key. The request is the
// field's own: a key renders the page only when the request turns sendable, or too long; the wish made is what is typed.
test("a key typed in a new wish renders nothing of the page; the wish is made with the last text typed", async () => {
  const container = setupMockDom();
  const proto = Object.getPrototypeOf(container);
  proto.focus = proto.focus ?? function () {};
  // What the page asks of the document beyond the mock: the field it focuses, the reduced-motion query.
  globalThis.document.getElementById = () => null;
  globalThis.matchMedia = () => ({
    matches: true,
    addEventListener() {},
    removeEventListener() {},
  });
  const below = (el, out = []) => {
    for (const child of el.childNodes) {
      out.push(child);
      below(child, out);
    }
    return out;
  };
  const props = (el) =>
    el[Object.keys(el).find((k) => k.startsWith("__reactProps$"))];
  const settle = async () => {
    for (let i = 0; i < 4; i++)
      await s.act(() => new Promise((r) => setTimeout(r, 0)));
  };
  const made = [];
  const wish = { id: "w1", title: "Carpet" };
  const transport = s.createRouterTransport(({ service }) => {
    service(s.WishService, {
      make: (req) => {
        made.push(req.prompt);
        return { wish };
      },
    });
  });
  const djinn = s.createDjinn(transport, 10);
  const done = [];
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
            { id: "page", onRender: () => renders++ },
            h(s.MakeWish, {
              projects: [],
              active: 0,
              lead: {
                provider: s.Provider.CLAUDE_CODE,
                sessionId: "lead-session",
                directory: "/workspace/lamp",
              },
              onMade: (w) => done.push(w.id),
              onClose() {},
            }),
          ),
        ),
      ),
    );
    await settle();
    const box = below(container).find((el) => el.nodeName === "TEXTAREA");
    assert.ok(box, "the request is open");
    const submit = () =>
      below(container).find(
        (el) => el.nodeName === "BUTTON" && el.attributes.type === "submit",
      );
    assert.equal(props(submit()).disabled, true, "nothing typed, nothing sent");
    // Typed as the browser does: the box holds the text, then React hears the change.
    const type = (value) =>
      s.act(() => {
        box.value = value;
        props(box).onChange({ target: box });
      });
    await type("B");
    await settle();
    assert.equal(props(submit()).disabled, false, "the first letter sends");
    const before = renders;
    for (const value of ["Bu", "Build", "Build a", "  Build a flying carpet. "])
      await type(value);
    await settle();
    assert.equal(renders, before, "the keys after the first render nothing");
    await s.act(async () =>
      props(below(container).find((el) => el.nodeName === "FORM")).onSubmit({
        preventDefault() {},
      }),
    );
    await settle();
    assert.deepEqual(made, ["Build a flying carpet."]);
    // The shape the page renders on: blank (spaces, format marks), to send, or over the API's limit.
    assert.equal(s.promptShape(" \n\u200b"), s.PromptShape.EMPTY);
    assert.equal(s.promptShape(" A carpet"), s.PromptShape.TEXT);
    assert.equal(s.promptShape("a".repeat(1_000_001)), s.PromptShape.TOO_LONG);
    assert.deepEqual(done, ["w1"]);
  } finally {
    s.act(() => root.unmount());
    delete globalThis.matchMedia;
    await new Promise((r) => setTimeout(r, 30));
    for (const handle of process._getActiveHandles())
      if (handle?.constructor?.name === "MessagePort") handle.unref();
  }
});

test("the sleep dialog finds the wish's tasks not over and the requests not merged, its own task first", () => {
  const task = (id, code, status, extra = {}) => ({
    id,
    code,
    title: `Task ${code}`,
    status,
    role: s.TaskRole.UNSPECIFIED,
    kind: s.TaskKind.WORK,
    ...extra,
  });
  const tasks = [
    task("t1", "W1", s.TaskStatus.RUNNING),
    task("t2", "W2", s.TaskStatus.DONE),
    task("t3", "W3", s.TaskStatus.CANCELLED),
    task("t4", "T4", s.TaskStatus.DONE, {
      kind: s.TaskKind.AZIMA,
      azima: { state: s.AzimaState.IN_PROGRESS },
    }),
    task("t5", "T5", s.TaskStatus.DONE, {
      kind: s.TaskKind.AZIMA,
      azima: { state: s.AzimaState.DONE },
    }),
    task("t6", "W6", s.TaskStatus.RUNNING, { role: s.TaskRole.INVESTIGATOR }),
    task("t7", "W7", s.TaskStatus.RUNNING, {
      babysit: { url: "https://github.com/acme/lamp/pull/7" },
    }),
    task("t8", "W8", s.TaskStatus.DONE, {
      babysit: {
        url: "https://github.com/acme/lamp/pull/8",
        doneTime: { seconds: 1n, nanos: 0 },
      },
    }),
  ];
  assert.deepEqual(
    s.sleepTasks(tasks).map((t) => t.code),
    ["W1", "T4"],
  );
  assert.deepEqual(
    s.sleepRequests(tasks).map((t) => t.code),
    ["W7"],
  );
  // The search finds them in their groups: tasks, azimas, requests; the question's own task first, untyped.
  const items = s.sleepItems({ aboutTaskId: "t4", taskId: "" }, tasks);
  assert.deepEqual(
    items.map((i) => `${i.group}:${i.until}`),
    ["tasks:W1", "azimas:T4", "requests:merged:W7"],
  );
  assert.deepEqual(
    s.searchSleep(items, "", new Set()).map((i) => i.code),
    ["T4", "W1", "W7"],
  );
  assert.equal(items[1].status, "this question's task");
  assert.match(items[2].title, /^#7 · Task W7$/);
  // Typed: in their groups, the code itself first, then a code that starts so, then the title; one taken is left
  // out.
  assert.deepEqual(
    s.searchSleep(items, "w", new Set()).map((i) => i.code),
    ["W1", "W7"],
  );
  assert.deepEqual(
    s.searchSleep(items, "w7", new Set(["W1"])).map((i) => i.code),
    ["W7"],
  );
  assert.deepEqual(
    s
      .searchSleep(items, "task", new Set(["W1", "merged:W7"]))
      .map((i) => i.code),
    ["T4"],
  );
});

// A Friday, 4 December 2026, at 16:50, on the window's clock.
const friday = new Date(2026, 11, 4, 16, 50);
const local = (y, m, d, h, min = 0) => s.rfc3339(new Date(y, m, d, h, min));

test("the sleep dialog's shortcuts are those of L137, the weekend not skipped, Tonight gone after 17:00", () => {
  const at = (now) => s.sleepShortcuts(now).map((x) => `${x.id} ${x.until}`);
  assert.deepEqual(at(friday), [
    "1h 1h",
    `tonight ${local(2026, 11, 4, 18)}`,
    // Tomorrow on a Friday is Saturday.
    `tomorrow ${local(2026, 11, 5, 9)}`,
    `monday ${local(2026, 11, 7, 9)}`,
    "3d 3d",
  ]);
  assert.deepEqual(
    at(new Date(2026, 11, 7, 17, 5)).map((x) => x.split(" ")[0]),
    ["1h", "tomorrow", "monday", "3d"],
  );
  // On a Monday, Monday is the next one.
  assert.equal(
    s.sleepShortcuts(new Date(2026, 11, 7, 8, 0))[3].until,
    local(2026, 11, 14, 9),
  );
  assert.match(s.rfc3339(friday), /^2026-12-04T16:50:00[+-]\d\d:\d\d$/);
  assert.equal(
    s.whenText(new Date(2026, 11, 4, 18), friday, "en"),
    "Today 06:00 PM",
  );
  assert.equal(
    s.whenText(new Date(2026, 11, 5, 9), friday, "en"),
    "Tomorrow 09:00 AM",
  );
  assert.equal(
    s.whenText(new Date(2026, 11, 7, 9), friday, "en"),
    "Mon, Dec 7 09:00 AM",
  );
});

test("what you type in the sleep dialog's search reads as --until does: delays, days, hours, a request's address", () => {
  const read = (text) => {
    const r = s.readTyped(text, friday);
    return (
      r &&
      (r.kind === "time"
        ? `time ${r.until}`
        : r.kind === "url"
          ? `url ${r.url}`
          : r.kind)
    );
  };
  assert.equal(read("3d"), "time 3d");
  assert.equal(read("1d12h"), "time 1d12h");
  assert.equal(read(" 2h "), "time 2h");
  assert.equal(read("0h"), "past");
  assert.equal(read("2026-12-10"), `time ${local(2026, 11, 10, 0)}`);
  assert.equal(read("2026-12-10 14:30"), `time ${local(2026, 11, 10, 14, 30)}`);
  assert.equal(read("at:2026-12-10T09:00"), `time ${local(2026, 11, 10, 9)}`);
  assert.equal(read("2026-12-10T09:00:00Z"), "time 2026-12-10T09:00:00Z");
  assert.equal(read("2026-10-20"), "past");
  // An hour alone is the next one to come: 14:30 is tomorrow's, 18:00 today's.
  assert.equal(read("14:30"), `time ${local(2026, 11, 5, 14, 30)}`);
  assert.equal(read("18:00"), `time ${local(2026, 11, 4, 18)}`);
  const pr = "https://github.com/acme/lamp/pull/48";
  assert.equal(read(pr), `url ${pr}`);
  assert.equal(read(`merged:${pr}`), `url ${pr}`);
  assert.equal(
    read("https://gitlab.com/acme/lamp/-/merge_requests/3"),
    "url https://gitlab.com/acme/lamp/-/merge_requests/3",
  );
  // Codes and words are a search, not a time.
  assert.equal(read("W12"), undefined);
  assert.equal(read("push"), undefined);
  assert.equal(read("done:W12"), undefined);
});

test("the sleep dialog sends a shortcut in three clicks, and what the search picks with it, all of it", async () => {
  const task = (id, code, status, extra = {}) => ({
    id,
    code,
    title: `Fix the ${code} push`,
    status,
    role: s.TaskRole.UNSPECIFIED,
    kind: s.TaskKind.WORK,
    ...extra,
  });
  const tasks = [
    task("t1", "W1", s.TaskStatus.RUNNING),
    task("t2", "W2", s.TaskStatus.PENDING),
    task("t7", "W7", s.TaskStatus.RUNNING, {
      babysit: { url: "https://github.com/acme/lamp/pull/7" },
    }),
  ];
  const sent = [];
  let closed = 0;
  const dialog = live(s.SleepQuestionDialog, {
    question: {
      id: "q1",
      code: "Q01",
      text: "Release now?",
      aboutTaskId: "t2",
    },
    tasks,
    currentWishId: "w1",
    now: friday,
    onClose: () => closed++,
    onSleep: async (wishId, id, until) => sent.push([wishId, id, until]),
  });
  const html = dialog.html();
  assert.match(html, /Sleep Q01 until…/);
  // No Later anywhere, the shortcuts with their exact time, Pick… folded.
  assert.match(html, />In 1 h<small>Today 05:50 PM<\/small>/);
  assert.match(html, />Tonight<small>Today 06:00 PM<\/small>/);
  assert.match(html, />Tomorrow 9:00<small>Tomorrow 09:00 AM<\/small>/);
  assert.match(html, />Monday 9:00<small>Mon, Dec 7 09:00 AM<\/small>/);
  assert.match(html, />In 3 days<small>/);
  assert.match(html, /aria-expanded="false"[^>]*>Pick…/);
  // The list is open on the question's own task, first.
  const rows = dialog.all("sleep-option");
  assert.equal(rows[0].props["aria-selected"], true);
  assert.match(
    dialog.html(),
    /W2<\/span><span class="sleep-option-title">Fix the W2 push<\/span><span class="sleep-option-status">this question&#x27;s task/,
  );
  // Nothing picked: nothing to send.
  assert.match(
    html,
    /<button type="submit" class="button accent"[^>]*disabled=""/,
  );

  // Tomorrow 9:00: the line says when, and Sleep sends it.
  dialog.all("sleep-shortcut")[2].props.onClick();
  assert.match(dialog.html(), /Wakes when <b>Tomorrow 09:00 AM<\/b>\./);
  await dialog.one("form").onSubmit({ preventDefault() {} });
  await dialog.settle();
  assert.deepEqual(sent, [["w1", "q1", [local(2026, 11, 5, 9)]]]);
  assert.equal(closed, 1);

  // "push" finds the tasks and the request; Enter picks the first, a click the request.
  const field = () => dialog.one("sleep-search-field");
  const key = (k, extra = {}) =>
    field().onKeyDown({ key: k, preventDefault() {}, ...extra });
  field().onText("push");
  assert.match(dialog.html(), /Fix the W1 <mark>push<\/mark>/);
  assert.match(dialog.html(), /Requests to merge/);
  key("Enter");
  assert.match(dialog.html(), /<span class="sleep-token">W1 is over/);
  field().onText("pull/7");
  dialog.all("sleep-option").at(-1).props.onClick();
  assert.match(dialog.html(), /W7&#x27;s request is merged/);
  // A delay typed is the time, in place of the shortcut; a text it does not know goes as it is.
  field().onText("1d12h");
  assert.match(dialog.html(), /In 1d12h · /);
  key("Enter");
  field().onText("done:W9");
  assert.match(dialog.html(), /Until “done:W9”, as Djinn reads it/);
  key("Enter");
  assert.match(
    dialog.html(),
    /Wakes when <b>W1 is over<\/b> and <b>W7&#x27;s request is merged<\/b> and <b>“done:W9”<\/b> and <b>Sun, Dec 6 04:50 AM<\/b>\./,
  );
  // Ctrl+Enter puts it to sleep.
  dialog
    .one("form")
    .onKeyDown({ key: "Enter", ctrlKey: true, preventDefault() {} });
  await dialog.settle();
  assert.deepEqual(sent[1], [
    "w1",
    "q1",
    ["W1", "merged:W7", "done:W9", "1d12h"],
  ]);

  // A token taken off leaves; Escape closes the list before the dialog.
  dialog.all("sleep-token")[0].props.children[1].props.onClick();
  assert.doesNotMatch(dialog.html(), /W1 is over/);
  const escape = {
    key: "Escape",
    defaultPrevented: false,
    preventDefault() {
      this.defaultPrevented = true;
    },
  };
  field().onKeyDown(escape);
  assert.equal(escape.defaultPrevented, true);
  assert.equal(dialog.all("sleep-list").length, 0);
});
