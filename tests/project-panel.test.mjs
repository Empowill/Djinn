// A project's settings page (src/project-page.tsx) and its parts (src/project-panel.tsx): its sources, checks, push
// cadence, reference branch, watchers, configuration. Run with `go tool task test-ui`.
import test from "node:test";
import assert from "node:assert/strict";

import { projectSync, screens } from "./screens.mjs";

const { s, h, live } = await screens();

test("a project's Skills tab lists the sources its skills declare: what each reads, how it stands, and Plug in or Unplug with what it does", async () => {
  const p1 = { id: "p1", name: "gong", git: true, directory: "/tmp/gong" };
  const sources = [
    {
      name: "gong/babysit-mr",
      skill: "babysit-mr",
      project: "gong",
      watch: "sh .agents/skills/babysit-mr/assigned.sh",
      every: "5m0s",
      summary:
        "The merge requests of this project assigned to you, read with glab.",
    },
    {
      name: "gong/mentions",
      skill: "mentions",
      project: "gong",
      watch: "mentions --new",
      every: "1h0m0s",
      plugged: true,
      lastRun: { endTime: { seconds: 1_760_000_000n, nanos: 0 }, items: 2 },
    },
    {
      name: "gong/noisy",
      skill: "noisy",
      project: "gong",
      error: "metadata.djinn.source.every: 10s is too often",
    },
    { name: "bell/other", skill: "other", project: "bell", every: "5m0s" },
  ];
  const render = async (list) => {
    const transport = s.createRouterTransport(({ service }) => {
      service(s.ProjectService, { show: () => ({ project: p1 }) });
      service(s.SkillService, { list: () => ({ skills: [] }) });
      service(s.InboxService, {
        list: () => ({ items: [] }),
        sources: () => ({ sources: list }),
      });
    });
    const djinn = s.createDjinn(transport, 10);
    await djinn.store.changed("", [s.Change.INBOX]);
    return s.renderToStaticMarkup(
      h(
        s.DjinnProvider,
        { djinn },
        h(s.ProjectPage, {
          project: p1,
          initialTab: "skills",
          initialShown: { project: p1, settings: [], notices: [], changes: [] },
          initialSkills: [],
        }),
      ),
    );
  };
  const html = await render(sources);
  assert.match(
    html,
    /<h4 class="settings-sub">Inbox sources<span class="config-from">on this machine<\/span><\/h4>/,
  );
  const rows = html
    .split('<li class="inbox-source-row">')
    .slice(1)
    .map((row) => row.slice(0, row.indexOf("</li>")));
  // Only this project's sources.
  assert.equal(rows.length, 3);
  assert.match(rows[0], /<strong>babysit-mr<\/strong>/);
  assert.match(
    rows[0],
    /<p>The merge requests of this project assigned to you, read with glab\.<\/p>/,
  );
  assert.match(rows[0], /Unplugged: runs nothing/);
  assert.match(
    rows[0],
    /<code>sh .agents\/skills\/babysit-mr\/assigned.sh<\/code>/,
  );
  // No setting's button in the accent colour: none is recommended.
  assert.match(
    rows[0],
    /class="button small secondary"[^>]*>.*Plug in<\/button>/,
  );
  assert.match(
    rows[0],
    /<p>Runs this command every 5m on this machine, logged in by its own tool; each item it prints becomes a card in the inbox\.<\/p>/,
  );
  assert.match(rows[1], /Plugged in, every 1h · last run [^<]+: 2 items/);
  assert.match(rows[1], />Unplug<\/button>/);
  // A source that cannot run says why, and offers nothing to plug in.
  assert.match(rows[2], /10s is too often/);
  assert.doesNotMatch(rows[2], /<button/);

  assert.match(
    await render([]),
    /No skill of this project declares a source\./,
  );
});

test("the project view lists the setup and the checks, when each runs, and how each last ran", () => {
  const none = s.renderToStaticMarkup(
    h(s.ProjectChecks, { setup: "", checks: [], runs: [] }),
  );
  assert.match(
    none,
    /No check: Djinn integrates this project&#x27;s work only into a wish&#x27;s own branch, untested/,
  );
  const html = s.renderToStaticMarkup(
    h(s.ProjectChecks, {
      setup: "npm ci",
      checks: [
        {
          name: "lint",
          command: "go tool task lint",
          when: [s.CheckWhen.COMMIT, s.CheckWhen.PUSH],
        },
        {
          name: "test",
          command: "go tool task test",
          when: [s.CheckWhen.PUSH],
        },
      ],
      runs: [
        {
          name: "setup",
          setup: true,
          passed: true,
          sha: "0123456789abcdef",
          durationMs: 61_000n,
          reason: "",
          output: "",
          endTime: { seconds: 1791640800n, nanos: 0 },
        },
        {
          name: "LINT",
          setup: false,
          passed: false,
          sha: "fedcba9876543210",
          durationMs: 2_000n,
          reason: "go tool task lint exited 1:\nmain.go:1: unused",
          output: "main.go:1: unused",
          endTime: { seconds: 1791640800n, nanos: 0 },
        },
      ],
    }),
  );
  assert.ok(
    html.indexOf("npm ci") < html.indexOf("go tool task lint") &&
      html.indexOf("go tool task lint") < html.indexOf("go tool task test"),
  );
  assert.match(
    html,
    /<strong>setup<\/strong><p><code>npm ci<\/code><\/p><p class="muted-text">Passed on 01234567, [^<]+, in 1m1s\.<\/p><\/div><span><span class="badge muted">makes a worktree ready<\/span>/,
  );
  assert.match(
    html,
    /<p class="login-message" title="main.go:1: unused">Failed on fedcba98, [^<]+: go tool task lint exited 1<\/p><\/div><span><span class="badge muted">before a commit<\/span><span class="badge muted">before a push<\/span>/,
  );
  assert.match(
    html,
    /<strong>test<\/strong><p><code>go tool task test<\/code><\/p><p class="muted-text">Not run yet\.<\/p>/,
  );
});

test("the project's Integration and push tab displays the push cadence setting, out-of-sync status, and push button", () => {
  const p1 = {
    id: "p1",
    name: "app",
    git: true,
    directory: "/tmp/app",
    remote: "git@github.com:org/app.git",
    push: s.ProjectPush.STANDARD,
    syncs: [projectSync("feat/x", 3, 0), projectSync("feat/y", 0, 0)],
  };
  const transport = s.createRouterTransport(({ service }) => {
    service(s.ProjectService, {
      show: () => ({ project: p1 }),
      push: () => ({}),
      setPush: () => ({ project: p1 }),
    });
    service(s.SkillService, {
      list: () => ({ skills: [] }),
    });
  });
  const djinn = s.createDjinn(transport, 10);
  const html = s.renderToStaticMarkup(
    h(
      s.DjinnProvider,
      { djinn },
      h(s.ProjectPage, {
        project: p1,
        initialTab: "integration",
        initialShown: { project: p1, settings: [] },
      }),
    ),
  );
  // The same short line as the side panel's: the branch, its counts, a small grey button.
  assert.match(
    html,
    /<div class="sync-line" title="Integration branch of the wish Lamp\n3 commits ahead of origin\/feat\/x"><span class="sync-branch">feat\/x<\/span><span class="sync-counts"><span class="sync-ahead">↑3<\/span><\/span><button type="button" class="icon-button sync-push" title="Push feat\/x"/,
  );
  assert.doesNotMatch(html, /feat\/y|button accent/);
  assert.match(
    html,
    /Pushes at an azima(?:'|&#x27;)s end or after 3 tasks and an hour\./,
  );
  assert.match(
    html,
    /<button type="button" class="active">Standard<\/button><button type="button" class="">On demand<\/button>/,
  );

  const p2 = {
    ...p1,
    push: s.ProjectPush.ON_DEMAND,
    syncs: [],
  };
  const htmlOnDemand = s.renderToStaticMarkup(
    h(
      s.DjinnProvider,
      { djinn },
      h(s.ProjectPage, {
        project: p2,
        initialTab: "integration",
        initialShown: { project: p2, settings: [] },
      }),
    ),
  );
  assert.match(htmlOnDemand, /Pushes only when you ask\./);
  assert.doesNotMatch(htmlOnDemand, /sync-line/);
  assert.match(
    htmlOnDemand,
    /<button type="button" class="">Standard<\/button><button type="button" class="active">On demand<\/button>/,
  );
});

// The reference branch chosen on the General tab (W149): Change reads the remote's branches, the current one first when this
// copy lacks it; the choice goes to your own file, and when it is yours it can be taken back. Never an accent button.
test("a project's reference branch is chosen from the remote's branches, and your choice taken back", async () => {
  const chosen = [];
  let refuse = false;
  const choice = live(s.BranchChoice, {
    reference: {
      branch: "main",
      ref: "origin/main",
      commit: "0458f74c",
      source: s.SettingSource.DEFAULT,
    },
    load: async () => ["dev", "main", "release"],
    onChoose: async (branch) => {
      chosen.push(branch);
      return !refuse;
    },
  });
  assert.equal(
    choice.html(),
    '<button type="button" class="button small secondary">Change</button>',
  );
  choice.one("button").onClick();
  assert.match(choice.html(), /Reading the remote(?:'|&#x27;)s branches…/);
  await choice.settle();
  let html = choice.html();
  assert.match(
    html,
    /<select aria-label="Reference branch"><option value="dev">dev<\/option><option value="main" selected="">main<\/option><option value="release">release<\/option><\/select>/,
  );
  assert.doesNotMatch(html, /Take your choice back|button accent/);
  assert.match(
    html,
    /<button type="submit" class="button small secondary" disabled="">Choose<\/button>/,
  );
  assert.match(html, /never in the repository/);
  choice.one("select").onChange({ target: { value: "dev" } });
  refuse = true;
  await choice.one("form").onSubmit({ preventDefault() {} });
  await choice.settle();
  assert.deepEqual(chosen, ["dev"]);
  assert.match(
    choice.html(),
    /<select/,
    "a refused choice keeps the list open",
  );
  refuse = false;
  await choice.one("form").onSubmit({ preventDefault() {} });
  await choice.settle();
  assert.deepEqual(chosen, ["dev", "dev"]);
  assert.match(
    choice.html(),
    /^<button type="button" class="button small secondary">Change<\/button>$/,
  );

  // Yours: the list offers to take it back, and keeps a branch this copy has not fetched.
  const yours = live(s.BranchChoice, {
    reference: {
      branch: "dev",
      ref: "origin/dev",
      commit: "",
      source: s.SettingSource.DEVELOPER,
    },
    load: async () => ["main"],
    onChoose: async (branch) => {
      chosen.push(branch);
      return true;
    },
  });
  yours.one("button").onClick();
  await yours.settle();
  html = yours.html();
  assert.match(
    html,
    /<option value="">Take your choice back: the team(?:'|&#x27;)s file, else Djinn(?:'|&#x27;)s default<\/option><option value="dev" selected="">dev<\/option><option value="main">main<\/option>/,
  );
  yours.one("select").onChange({ target: { value: "" } });
  await yours.one("form").onSubmit({ preventDefault() {} });
  assert.deepEqual(chosen, ["dev", "dev", ""]);

  // Branches it cannot read: the error, and Cancel to close the list.
  const unread = live(s.BranchChoice, {
    load: async () => {
      throw new Error("git for-each-ref: not a git repository");
    },
    onChoose: async () => true,
  });
  unread.one("button").onClick();
  await unread.settle();
  assert.match(unread.html(), /not a git repository/);
  assert.doesNotMatch(unread.html(), /<select/);
  unread.all("button").at(-1).props.onClick();
  assert.match(unread.html(), /^<button[^>]*>Change<\/button>$/);
});

// The watcher commands a developer allows in a project, on its Permissions tab: each with a button that takes it back, and a
// field that allows one more, kept in their own settings.
test("a project's Permissions tab lists the watcher commands you allow", () => {
  const html = s.renderToStaticMarkup(
    h(s.WatchCommands, {
      commands: ["go run ./.agents/skills/babysit-mr-acme/mrwatch"],
      onAllow: async () => true,
      onRevoke() {},
    }),
  );
  assert.match(
    html,
    /<div class="setting-row"><div><code>go run \.\/\.agents\/skills\/babysit-mr-acme\/mrwatch<\/code><\/div><button type="button" class="button secondary">Take back<\/button><\/div>/,
  );
  assert.match(html, /never in the repository/);
  assert.match(
    html,
    /<form class="folder-field"><input aria-label="Watcher command to allow"[^>]*\/><button type="submit" class="button secondary" disabled="">Allow<\/button><\/form>/,
  );
  const none = s.renderToStaticMarkup(
    h(s.WatchCommands, {
      commands: [],
      onAllow: async () => true,
      onRevoke() {},
    }),
  );
  assert.doesNotMatch(none, /Take back/);
});

// The project's settings page (W148): a thing to fix says what it is, the error as read, and what settles it,
// a button never alone and never in the accent colour; the reference branch says its ref, commit and where its name
// comes from; each skill says its role for Djinn; each setting where it comes from, those at the default folded.
test("a project's configuration says what to fix, its reference branch, each skill's role and where each setting comes from", () => {
  const render = (el) => s.renderToStaticMarkup(el);
  const unreadable = render(
    h(s.NoticeLine, {
      notice: {
        kind: s.ProjectNoticeKind.TO_FIX,
        topic: s.ProjectNoticeTopic.SKILL,
        subject: "file-ticket",
        text: "Djinn cannot read the skill file-ticket.",
        detail: "yaml: line 3: did not find expected key",
        action: s.ProjectNoticeAction.FIX_FILE,
        file: "/tmp/shop/.agents/skills/file-ticket/SKILL.md",
        command: "",
      },
      busy: false,
      onAct() {},
    }),
  );
  assert.match(unreadable, /^<div class="notice to-fix">/);
  assert.match(
    unreadable,
    /<span>Djinn cannot read the skill file-ticket\.<\/span><\/p><pre class="notice-detail">yaml: line 3: did not find expected key<\/pre>/,
  );
  assert.match(
    unreadable,
    /To fix in <span class="command"><code>\/tmp\/shop\/\.agents\/skills\/file-ticket\/SKILL\.md<\/code>/,
  );
  assert.doesNotMatch(unreadable, /From a terminal/);

  // A warning (Q21): what Djinn ignores and goes on without, quieter than a thing to fix, the file and field named.
  const ignored = render(
    h(s.NoticeLine, {
      notice: {
        kind: s.ProjectNoticeKind.WARNING,
        topic: s.ProjectNoticeTopic.SETTINGS,
        subject: "djinn.yaml",
        text: "Djinn ignores a field of the project's djinn.yaml it does not know: the rest of the file applies.",
        detail: "unknown field containers.memroy_mib",
        action: s.ProjectNoticeAction.FIX_FILE,
        file: "/tmp/shop/djinn.yaml",
        command: "",
      },
      busy: false,
      onAct() {},
    }),
  );
  assert.match(
    ignored,
    /^<div class="notice warning"><p class="notice-text"><svg[^>]*lucide-triangle-alert/,
  );
  assert.match(
    ignored,
    /<pre class="notice-detail">unknown field containers\.memroy_mib<\/pre><p class="notice-where">To fix in <span class="command"><code>\/tmp\/shop\/djinn\.yaml<\/code>/,
  );

  // To fix counts what the gear and the inbox line count (Project.to_fix, Q21 B): the things to fix, never a warning,
  // which shows under them without entering the count.
  const warning = {
    kind: s.ProjectNoticeKind.WARNING,
    topic: s.ProjectNoticeTopic.SETTINGS,
    subject: "djinn.yaml",
    text: "Djinn ignores a field of the project's djinn.yaml it does not know: the rest of the file applies.",
    detail: "",
    action: s.ProjectNoticeAction.FIX_FILE,
    file: "/tmp/shop/djinn.yaml",
    command: "",
  };
  const error = {
    ...warning,
    kind: s.ProjectNoticeKind.TO_FIX,
    subject: ".agents/djinn.yaml",
    text: "Djinn cannot read the project's settings.",
    file: "/tmp/shop/.agents/djinn.yaml",
  };
  const box = (notices) => {
    const toFix = notices.filter((n) => n.kind === s.ProjectNoticeKind.TO_FIX);
    const warnings = notices.filter(
      (n) => n.kind === s.ProjectNoticeKind.WARNING,
    );
    return {
      html: render(h(s.ToFixBox, { toFix, warnings, busy: "", onAct() {} })),
      gear: render(
        h(s.ProjectGear, {
          project: { id: "p2", name: "shop", toFix: toFix.length },
          onOpen() {},
        }),
      ),
    };
  };
  const warned = box([warning]);
  assert.match(
    warned.html,
    /^<section class="config-box "><h3><svg[^>]*lucide-triangle-alert[^]*?<\/svg>To fix<\/h3><div class="notice warning">/,
  );
  assert.doesNotMatch(warned.html, /\(\d+\)|lucide-flame/);
  assert.match(warned.gear, /class="icon-button project-gear "/);
  assert.doesNotMatch(warned.gear, /project-flame/);
  const both = box([warning, error]);
  assert.match(
    both.html,
    /^<section class="config-box to-fix"><h3><svg[^>]*lucide-flame[^]*?<\/svg>To fix \(1\)<\/h3><div class="notice to-fix">[^]*<div class="notice warning">/,
  );
  assert.match(
    both.gear,
    /class="icon-button project-gear hot" title="[^"]*1 thing to fix/,
  );
  assert.equal(box([]).html, "");

  const acted = [];
  const offered = render(
    h(s.NoticeLine, {
      notice: {
        kind: s.ProjectNoticeKind.TO_FIX,
        topic: s.ProjectNoticeTopic.SOURCE,
        subject: "djinn/babysit-pr",
        text: "The skill babysit-pr offers an inbox source this machine has not decided on.",
        detail: "",
        action: s.ProjectNoticeAction.PLUG_SOURCE,
        file: "",
        command: "djinn inbox plug djinn/babysit-pr",
      },
      busy: false,
      onAct: (plug) => acted.push(plug),
    }),
  );
  assert.doesNotMatch(offered, /notice-detail|button accent/);
  assert.match(
    offered,
    /<div class="notice-choice"><button type="button" class="button small secondary">.*Plug in<\/button><p>Its command runs on this machine; each item it prints becomes a card in the inbox\.<\/p><\/div><div class="notice-choice"><button type="button" class="button small secondary">.*Say no<\/button><p>It runs nothing on this machine, and the project stops asking\.<\/p><\/div>/,
  );
  assert.match(
    offered,
    /From a terminal: <span class="command"><code>djinn inbox plug djinn\/babysit-pr<\/code>/,
  );

  const shown = {
    repositoryFile: "/tmp/djinn/.agents/djinn.yaml",
    developerFile: "/home/you/.config/djinn/projects/p1/settings.txtpb",
  };
  const reference = render(
    h(s.ReferenceBranch, {
      reference: {
        branch: "main",
        ref: "origin/main",
        commit: "0458f74c0ffee",
        source: s.SettingSource.DEFAULT,
        checkedOut: "feature",
      },
      missing: false,
      notices: [
        {
          kind: s.ProjectNoticeKind.INFORMATION,
          topic: s.ProjectNoticeTopic.BRANCH,
          text: "Your copy has feature checked out, not the reference branch origin/main.",
        },
      ],
      shown,
    }),
  );
  assert.match(
    reference,
    /<strong>Reference branch<\/strong><p><code>main<\/code> origin\/main at 0458f74 <span class="config-from">Djinn(?:'|&#x27;)s default<\/span><\/p>/,
  );
  assert.match(reference, /pull requests aim at it/);
  assert.match(
    reference,
    /<p>Your copy has feature checked out, not the reference branch origin\/main\.<\/p>/,
  );
  const named = render(
    h(s.ReferenceBranch, {
      reference: {
        branch: "dev",
        ref: "origin/dev",
        commit: "",
        source: s.SettingSource.DEVELOPER,
        checkedOut: "dev",
      },
      missing: true,
      notices: [],
      shown,
    }),
  );
  assert.match(
    named,
    /<code>dev<\/code> origin\/dev, not in this copy yet <span class="config-from" title="\/home\/you\/\.config\/djinn\/projects\/p1\/settings\.txtpb">your file<\/span>/,
  );
  assert.match(
    render(h(s.ReferenceBranch, { missing: true, notices: [], shown })),
    /None found: see “To fix”\./,
  );
  assert.equal(
    render(h(s.ReferenceBranch, { missing: false, notices: [], shown })),
    "",
  );
  assert.doesNotMatch(reference, /Change/);
  assert.match(
    render(
      h(s.ReferenceBranch, {
        missing: true,
        notices: [],
        shown,
        load: async () => [],
        onChoose: async () => true,
      }),
    ),
    /None found: see “To fix”\.<\/p><p class="muted-text">.*<\/p><button type="button" class="button small secondary">Change<\/button>/,
  );

  const project = { id: "p1", name: "djinn", directory: "/tmp/djinn" };
  const skill = (extra) =>
    render(
      h(s.SkillLine, {
        project,
        toFix: false,
        skill: {
          project: "djinn",
          name: "babysit-pr",
          source: "",
          directory: "/tmp/djinn/.agents/skills/babysit-pr",
          description: "Babysits a pull request.",
          missing: "",
          template: "",
          inboxSource: "",
          babysit: "",
          ...extra,
        },
      }),
    );
  assert.match(
    skill({
      template: "Babysit PR #{number}",
      inboxSource: "sh inbox.sh",
      babysit: "sh watch.sh {number}",
    }),
    /<strong>babysit-pr<\/strong><span class="config-from">\.agents\/skills<\/span><p>Babysits a pull request\.<\/p><p class="skill-role">Wish template “Babysit PR #\{number\}” · Inbox source · Babysits the project(?:'|&#x27;)s pull requests<\/p>/,
  );
  assert.match(
    skill({}),
    /<p class="skill-role">Know-how for the workers: no wish template, inbox source nor babysit for Djinn\.<\/p>/,
  );
  assert.match(
    render(
      h(s.SkillLine, {
        project,
        toFix: true,
        skill: {
          name: "file-ticket",
          source: "",
          directory: "/tmp/djinn/.claude/skills/file-ticket",
          description: "",
          missing: "",
        },
      }),
    ),
    /<span class="config-from">\.claude\/skills<\/span>.*<p class="skill-role to-fix">Djinn cannot use all of it: see “To fix”\.<\/p>/,
  );
  const summoned = skill({
    source: "shop/acceptance",
    name: "acceptance",
    directory: "/tmp/shop/.agents/skills/acceptance",
  });
  assert.match(
    summoned,
    /<span class="badge muted">from shop\/acceptance<\/span>/,
  );
  assert.doesNotMatch(summoned, /config-from/);

  // Each setting shows its value in the repository's file, in yours, and the one retained (W111): yours wins, the
  // repository's it overrides struck; a side that does not set it says absent.
  const settings = render(
    h(s.SettingsTable, {
      title: "Worker defaults",
      shown: {
        ...shown,
        settings: [
          {
            name: "max_budget_usd",
            value: "15",
            source: s.SettingSource.DEVELOPER,
            repository: "10",
            developer: "15",
          },
          { name: "model", value: "", source: s.SettingSource.DEFAULT },
          {
            name: "merge_main",
            value: "release",
            source: s.SettingSource.REPOSITORY,
            repository: "release",
          },
        ],
      },
      rows: [
        { name: "max_budget_usd" },
        { name: "model" },
        { name: "merge_main" },
        { name: "nope" },
      ],
    }),
  );
  const row = (name) =>
    settings.match(new RegExp(`<tr data-setting="${name}">.*?</tr>`))?.[0] ??
    "";
  assert.match(
    row("max_budget_usd"),
    /Budget per task.*<code class="setting-key">max_budget_usd<\/code>.*<td data-side="repository"><code class="setting-struck">10<\/code><\/td><td data-side="local"><code class="">15<\/code><\/td><td data-side="retained"><span class="setting-retained">15<\/span><span class="config-from" title="\/home\/you\/\.config\/djinn\/projects\/p1\/settings\.txtpb">your file<\/span>/,
  );
  assert.match(
    row("model"),
    /<td data-side="repository"><span class="setting-absent">absent<\/span><\/td><td data-side="local"><span class="setting-absent">absent<\/span><\/td><td data-side="retained"><span class="setting-retained">not set<\/span><span class="config-from"[^>]*>Djinn(?:'|&#x27;)s default</,
  );
  assert.match(
    row("merge_main"),
    /<td data-side="repository"><code class="">release<\/code>.*the team(?:'|&#x27;)s file/,
  );
  // A setting Djinn does not list shows no row.
  assert.doesNotMatch(settings, /nope/);
});

// The journal of changes (W151): each commit of the reference branch that changed the configuration, when, which and
// who, what it changed in sentences; one that waits for your look has the flame, its asking lines marked, and Seen
// with what it does; the others say they were applied. A failed fetch is said with git's own words.
test("the journal of configuration changes says each change, and marks seen those that wait for your look", () => {
  const at = { seconds: 1760000000n, nanos: 0 };
  const seen = [];
  const waiting = {
    id: "c1",
    ref: "origin/main",
    commit: "7290747aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    author: "Skayfa",
    title: "Allow curl",
    commitTime: at,
    commits: 1,
    firstLook: false,
    lines: [
      {
        text: "Permissions: 1 more command the workers may run: curl.",
        asks: true,
      },
      { text: "New check e2e before a push: go tool task e2e.", asks: false },
    ],
  };
  const applied = {
    ...waiting,
    id: "c2",
    commit: "bf53c16bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    title: "Change acceptance",
    lines: [
      { text: "The skill acceptance changes its instructions.", asks: false },
    ],
  };
  const history = { ...applied, id: "c3", firstLook: true, commits: 3 };
  const out = s.renderToStaticMarkup(
    h(s.ConfigChanges, {
      watch: {
        ref: "origin/main",
        fetchError: "fetch main from origin: could not read Username",
      },
      changes: [waiting, applied, history],
      busy: "",
      onSeen: (c) => seen.push(c.id),
    }),
  );
  assert.match(
    out,
    /<h3>What changed on origin\/main<span class="config-from">watched every 5 min<\/span><\/h3>/,
  );
  assert.match(
    out,
    /<pre class="notice-detail">fetch main from origin: could not read Username<\/pre>/,
  );
  assert.match(
    out,
    /<div class="config-line config-change waits">.*<code>7290747<\/code><span>Skayfa<\/span><\/p><strong>Allow curl<\/strong>/,
  );
  assert.match(
    out,
    /<li class="asks">Permissions: 1 more command the workers may run: curl\.<\/li><li class="">New check e2e/,
  );
  assert.match(
    out,
    /Seen<\/button><p>Djinn applies it already: the gear stops lighting for it\./,
  );
  assert.match(out, /<code>bf53c16<\/code>.*Applied, nothing to decide\./);
  assert.match(
    out,
    /3 commits.*Before Djinn watched it: applied, nothing to decide\./,
  );
  assert.doesNotMatch(out, /button accent/);
  assert.equal((out.match(/Seen<\/button>/g) ?? []).length, 1);

  const none = s.renderToStaticMarkup(
    h(s.ConfigChanges, {
      watch: { ref: "origin/dev", fetchError: "" },
      changes: [],
      busy: "",
      onSeen() {},
    }),
  );
  assert.match(
    none,
    /Nothing changed in the configuration since Djinn watches it\./,
  );
  assert.doesNotMatch(none, /notice-detail/);
});

test("the Summoning Circle lists one global row per kind of worker, shows each model once by label, stores and sends canonical model IDs, and defaults non-lead rows to Same as lead", async () => {
  const initialRows = [
    {
      kind: s.WorkerKind.LEAD,
      provider: s.Provider.CLAUDE,
      model: "claude-sonnet-5-5",
    },
    {
      kind: s.WorkerKind.INVESTIGATION,
      provider: s.Provider.UNSPECIFIED,
      model: "",
    },
    { kind: s.WorkerKind.MOCKUP, provider: s.Provider.UNSPECIFIED, model: "" },
    { kind: s.WorkerKind.IFRIT, provider: s.Provider.UNSPECIFIED, model: "" },
    {
      kind: s.WorkerKind.WORK,
      provider: s.Provider.ANTIGRAVITY,
      model: "Gemini 4 Argon (High)",
    },
    {
      kind: s.WorkerKind.CORRECTION,
      provider: s.Provider.UNSPECIFIED,
      model: "",
    },
    { kind: s.WorkerKind.REVIEW, provider: s.Provider.UNSPECIFIED, model: "" },
    {
      kind: s.WorkerKind.QUESTION,
      provider: s.Provider.UNSPECIFIED,
      model: "",
    },
  ];
  const calls = [];
  const transport = s.createRouterTransport(({ service }) => {
    service(s.LeadService, {
      getCircle: () => ({ rows: initialRows }),
      setCircle: (req) => {
        calls.push(req);
        return { rows: initialRows };
      },
    });
  });
  const djinn = s.createDjinn(transport, 10);
  const html = s.renderToStaticMarkup(
    h(
      s.DjinnProvider,
      { djinn },
      h(s.SummoningCircle, { initialRows, onClose() {} }),
    ),
  );

  // All 8 worker kinds appear in order, global to Djinn.
  const expectedLabels = [
    "Djinn (lead)",
    "Investigation",
    "Mockup",
    "Ifrit",
    "Work",
    "Merge correction",
    "Merge review",
    "Question investigator",
  ];
  const [rowsHtml] = html.split('<section class="config-box summoning-bulk">');
  const rowChunks = rowsHtml
    .split('<div class="setting-row summoning-row">')
    .slice(1)
    .map((chunk) => chunk.split("</select>")[0] + "</select>");
  assert.equal(rowChunks.length, expectedLabels.length);
  expectedLabels.forEach((label, idx) => {
    assert.match(
      rowChunks[idx],
      new RegExp(`<strong>${label.replace(/[()]/g, "\\$&")}<\\/strong>`),
    );
  });

  // Lead row does not offer "Same as lead", selects its canonical model ID, and offers Antigravity (gemini-4-argon-high) and Claude Fable 5.1.
  assert.doesNotMatch(rowChunks[0], /Same as lead/);
  assert.match(
    rowChunks[0],
    /<option value="claude-sonnet-5-5" selected="">Claude Sonnet 5\.5<\/option>/,
  );
  assert.match(
    rowChunks[0],
    /<option value="claude-fable-5-1">Claude Fable 5\.1<\/option>/,
  );
  assert.match(
    rowChunks[0],
    /<option value="gemini-4-argon-high">Gemini 4 Argon \(High\)<\/option>/,
  );

  // Non-lead rows offer "Same as lead" (value="") as the first option and default to it when unset.
  for (const idx of [1, 2, 3, 5, 6, 7]) {
    assert.match(
      rowChunks[idx],
      /<option value="" selected="">Same as lead<\/option>/,
    );
  }

  // Work row had legacy label "Gemini 4 Argon (High)": normalized to canonical ID "gemini-4-argon-high", shown once by label.
  assert.match(
    rowChunks[4],
    /<option value="gemini-4-argon-high" selected="">Gemini 4 Argon \(High\)<\/option>/,
  );

  // Every dropdown shows each model at most once (unique values and unique labels), and every non-empty value is in the shared price table (internal/usage/prices.yaml).
  const sharedModels = s.getDefaultPriceTable().models;
  for (let i = 0; i < rowChunks.length; i++) {
    const opts = [
      ...rowChunks[i].matchAll(
        /<option value="([^"]*)"[^>]*>([^<]+)<\/option>/g,
      ),
    ];
    const values = opts.map((m) => m[1]);
    const labels = opts.map((m) => m[2]);
    assert.equal(
      new Set(values).size,
      values.length,
      `row ${expectedLabels[i]} has duplicate option values: ${values.join(", ")}`,
    );
    assert.equal(
      new Set(labels).size,
      labels.length,
      `row ${expectedLabels[i]} has duplicate option labels: ${labels.join(", ")}`,
    );
    for (const v of values) {
      assert.doesNotMatch(
        v,
        /\s/,
        `row ${expectedLabels[i]} option value "${v}" must not contain spaces`,
      );
      if (v !== "") {
        assert.ok(
          Object.hasOwn(sharedModels, v),
          `row ${expectedLabels[i]} option value "${v}" is not in internal/usage/prices.yaml`,
        );
      }
    }
  }

  // Unverified hand-written IDs never appear in the circle.
  for (const unverified of [
    "claude-opus-5-8",
    "gemini-3.8-pro-high",
    "gpt-5.5-codex",
  ]) {
    assert.doesNotMatch(html, new RegExp(unverified));
  }

  // Unsigned provider (Codex not signed in) and driven lead (Antigravity leadSupported=false):
  // - Codex models are never offered as selectable choices; Codex shows greyed with how to sign in (`codex login`).
  // - On the Lead row, Antigravity shows greyed with the tooltip explaining why the driven lead cannot run it, while non-lead rows still offer Antigravity models.
  const leadReason =
    "antigravity cannot be driven as a lead: agy demands its own workspace trust file and refuses a session that may not edit every file of its folder; move the lead to claude or codex";
  const restrictedProviders = [
    {
      provider: s.Provider.CLAUDE,
      signedIn: true,
      loginCommand: "claude auth login",
      leadSupported: true,
    },
    {
      provider: s.Provider.CODEX,
      signedIn: false,
      loginCommand: "codex login",
      leadSupported: true,
    },
    {
      provider: s.Provider.ANTIGRAVITY,
      signedIn: true,
      loginCommand: "agy",
      leadSupported: false,
      leadUnavailableReason: leadReason,
    },
  ];
  const restrictedHtml = s.renderToStaticMarkup(
    h(
      s.DjinnProvider,
      { djinn },
      h(s.SummoningCircle, {
        initialRows,
        initialProviders: restrictedProviders,
        onClose() {},
      }),
    ),
  );
  // The agents' lines above (agent-setup.tsx) say where each stands; the rows say how to sign one in.
  assert.doesNotMatch(restrictedHtml, /summoning-providers/);
  // No Codex model is offered as a choice anywhere when Codex is not signed in.
  assert.doesNotMatch(restrictedHtml, /value="gpt-5\.5"/);
  assert.doesNotMatch(restrictedHtml, /value="gpt-5\.3-codex"/);
  assert.match(
    restrictedHtml,
    /<option disabled="" title="sign in with codex login">Codex — sign in with codex login<\/option>/,
  );
  const [restrictedRowsHtml] = restrictedHtml.split(
    '<section class="config-box summoning-bulk">',
  );
  const restrictedRows = restrictedRowsHtml
    .split('<div class="setting-row summoning-row">')
    .slice(1);
  // Lead row shows Antigravity greyed with the tooltip instead of offering its models or hiding it.
  assert.doesNotMatch(restrictedRows[0], /value="gemini-4-argon-high"/);
  assert.match(
    restrictedRows[0],
    new RegExp(
      `<span class="summoning-provider unsigned lead-unavailable" title="${leadReason}">Antigravity<\\/span>`,
    ),
  );
  assert.match(
    restrictedRows[0],
    new RegExp(
      `<option disabled="" title="${leadReason}">Antigravity — ${leadReason}<\\/option>`,
    ),
  );
  // Work row still offers Antigravity models when Antigravity is signed in.
  assert.match(
    restrictedRows[4],
    /<option value="gemini-4-argon-high" selected="">Gemini 4 Argon \(High\)<\/option>/,
  );

  // Canonical IDs are sent when a model or "Same as lead" is chosen in the circle.
  const circle = live(s.SummoningCircle, {
    initialRows,
    onChoose: async (req) => {
      calls.push(req);
      return initialRows.map((r) =>
        r.kind === req.kind
          ? { kind: req.kind, provider: req.provider, model: req.model }
          : r,
      );
    },
    onClose() {},
  });
  const selects = circle.all("select");
  assert.equal(selects.length, 8);
  // Choose "Gemini 4 Argon (High)" on Lead (index 0) -> sends canonical ID "gemini-4-argon-high" and Provider.ANTIGRAVITY.
  selects[0].props.onChange({ target: { value: "gemini-4-argon-high" } });
  await circle.settle();
  assert.deepEqual(calls[0], {
    kind: s.WorkerKind.LEAD,
    provider: s.Provider.ANTIGRAVITY,
    model: "gemini-4-argon-high",
  });
  // Choose "Gemini 4 Argon (High)" on Investigation (index 1) -> sends canonical ID "gemini-4-argon-high" and Provider.ANTIGRAVITY.
  circle.all("select")[1].props.onChange({
    target: { value: "gemini-4-argon-high" },
  });
  await circle.settle();
  assert.deepEqual(calls[1], {
    kind: s.WorkerKind.INVESTIGATION,
    provider: s.Provider.ANTIGRAVITY,
    model: "gemini-4-argon-high",
  });
  // Choose "Same as lead" on Work (index 4) -> sends empty model and Provider.UNSPECIFIED.
  circle.all("select")[4].props.onChange({ target: { value: "" } });
  await circle.settle();
  assert.deepEqual(calls[2], {
    kind: s.WorkerKind.WORK,
    provider: s.Provider.UNSPECIFIED,
    model: "",
  });
  assert.equal(
    s.canonicalModelId("Gemini 4 Argon (High)"),
    "gemini-4-argon-high",
  );
  // Claude Code's aliases stay as they are: the agent resolves them to its newest model at each start (Q64 A).
  assert.equal(s.canonicalModelId("sonnet"), "sonnet");
  assert.equal(s.canonicalModelId("opus"), "opus");
  assert.equal(s.canonicalModelId("Claude Opus 5.6"), "claude-opus-5-6");
  assert.equal(
    s.modelLabel({ id: "opus", label: "Claude Opus 5.6", latest: true }),
    "Claude Opus 5.6, always the newest",
  );
  assert.equal(
    s.modelLabel({ id: "claude-opus-5-6", label: "Claude Opus 5.6" }),
    "Claude Opus 5.6",
  );
  assert.equal(s.shortModel("Gemini 4 Argon (High)"), "gemini 4 argon");
});

test("a slower in-flight ProjectService/Show response does not overwrite a newer reshow after saying no to a source", async () => {
  const { setupMockDom } = await import("./screens.mjs");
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
  const settle = async () => {
    for (let i = 0; i < 4; i++)
      await s.act(() => new Promise((r) => setTimeout(r, 0)));
  };

  const text = (node) =>
    node.childNodes.length > 0
      ? node.childNodes.map(text).join("")
      : (node.nodeValue ?? node.textContent ?? "");
  const p1 = { id: "p1", name: "gong", git: true, directory: "/tmp/gong" };
  const sourceItem = {
    name: "gong/babysit-mr",
    skill: "babysit-mr",
    project: "gong",
    watch: "sh .agents/skills/babysit-mr/assigned.sh",
    every: "5m0s",
  };
  const staleNotice = {
    kind: s.ProjectNoticeKind.TO_FIX,
    topic: s.ProjectNoticeTopic.SOURCE,
    subject: "gong/babysit-mr",
    text: "The skill babysit-mr offers an inbox source this machine has not decided on.",
    detail: "",
    action: s.ProjectNoticeAction.PLUG_SOURCE,
    file: "",
    command: "djinn inbox plug gong/babysit-mr",
  };
  let showCalls = 0;
  let resolveSlowShow;
  let currentSources = [sourceItem];
  const transport = s.createRouterTransport(({ service }) => {
    service(s.WishService, {
      list: () => ({ wishes: [] }),
      watch: async function* () {},
    });
    service(s.ProjectService, {
      list: () => ({ projects: [p1] }),
      show: () => {
        showCalls++;
        if (showCalls === 1) {
          return { project: p1, notices: [staleNotice], settings: [] };
        }
        if (showCalls === 2) {
          // Slow in-flight Show that still carries the stale toFix notice.
          return new Promise((resolve) => {
            resolveSlowShow = () =>
              resolve({ project: p1, notices: [staleNotice], settings: [] });
          });
        }
        return { project: p1, notices: [], settings: [] };
      },
    });
    service(s.SkillService, { list: () => ({ skills: [] }) });
    service(s.InboxService, {
      list: () => ({ items: [] }),
      sources: () => ({ sources: currentSources }),
      unplug: () => ({}),
    });
  });
  const djinn = s.createDjinn(transport, 10);
  await djinn.store.changed("", [s.Change.PROJECT, s.Change.INBOX]);
  const root = s.createRoot(container);
  try {
    await s.act(async () => {
      root.render(
        h(s.DjinnProvider, { djinn }, h(s.ProjectPage, { project: p1 })),
      );
    });
    await settle();
    const hasToFix = () =>
      below(container).some((el) =>
        String(el.attributes?.class ?? "").includes("to-fix"),
      );
    assert.equal(hasToFix(), true);

    // Trigger a second Show (slow) by refreshing sources, then a third Show (fast, empty notices) by clicking "Say no".
    currentSources = [{ ...sourceItem, every: "10m0s" }];
    await s.act(async () => {
      await djinn.store.changed("", [s.Change.INBOX]);
    });
    await settle();
    assert.equal(showCalls, 2);

    const sayNo = below(container).find(
      (el) => el.nodeName === "BUTTON" && text(el).includes("Say no"),
    );
    assert.ok(sayNo);
    await s.act(async () => {
      props(sayNo).onClick();
    });
    await settle();
    assert.ok(showCalls >= 3);
    assert.equal(hasToFix(), false);

    // Now let the slower Show #2 finish: it must not put the stale to-fix notice back.
    await s.act(async () => {
      resolveSlowShow();
    });
    await settle();
    assert.equal(hasToFix(), false);
  } finally {
    s.act(() => root.unmount());
    await new Promise((r) => setTimeout(r, 30));
    for (const handle of process._getActiveHandles())
      if (handle?.constructor?.name === "MessagePort") handle.unref();
  }
});

// The project's settings page (W111, L23): its tabs, the life of a worktree with the install optional and on or off
// (C9), the checks sourced as djinn.yaml (C10), the gates read-only with one turned off here, and where
// permissions.txtpb applies, agent by agent (C12).
test("a project's settings page shows its tabs, the install optional, checks from djinn.yaml, gates and where permissions apply", () => {
  const p1 = {
    id: "p1",
    name: "lantern",
    git: true,
    directory: "/tmp/lantern",
  };
  const base = {
    project: p1,
    repositoryFile: "/tmp/lantern/.agents/djinn.yaml",
    developerFile: "/home/you/.config/djinn/projects/p1/settings.txtpb",
    notices: [],
    changes: [],
    checks: [
      {
        name: "lint",
        command: "go tool task lint",
        when: [s.CheckWhen.COMMIT],
      },
    ],
    setup: "npm ci",
    watchCommands: ["gh pr checks"],
    serveCommands: [],
    workersBrief:
      "Djinn checks this project's work before it merges a task's work, with `djinn gate run lint -- go tool task lint`.",
    // The workers' instructions by kind (W114): the general text from the repository, the mockup's in the three layers,
    // the ifrit's from the Summoning Circle alone, the work and investigation kinds on the general text.
    instructions: [
      {
        kind: s.InstructionKind.GENERAL,
        text: "Run the tasks, not the tools.",
        source: s.SettingSource.REPOSITORY,
        repository: "Run the tasks, not the tools.",
      },
      {
        kind: s.InstructionKind.WORK,
        text: "Run the tasks, not the tools.",
        source: s.SettingSource.REPOSITORY,
        general: true,
      },
      {
        kind: s.InstructionKind.INVESTIGATION,
        text: "Run the tasks, not the tools.",
        source: s.SettingSource.REPOSITORY,
        general: true,
      },
      {
        kind: s.InstructionKind.MOCKUP,
        text: "Dark first.",
        source: s.SettingSource.DEVELOPER,
        machine: "Light first.",
        repository: "Both themes.",
        developer: "Dark first.",
      },
      {
        kind: s.InstructionKind.IFRIT,
        text: "Say the URL.",
        source: s.SettingSource.MACHINE,
        machine: "Say the URL.",
      },
    ],
    permissions: {
      edit: true,
      mode: 1,
      network: false,
      commands: ["git status"],
      deniedCommands: ["git push"],
    },
    settings: [
      {
        name: "setup",
        value: "npm ci",
        source: s.SettingSource.REPOSITORY,
        repository: "npm ci",
      },
      { name: "install", value: "", source: s.SettingSource.DEFAULT },
      {
        name: "checks",
        value: "lint: go tool task lint (commit)",
        source: s.SettingSource.REPOSITORY,
        repository: "lint: go tool task lint (commit)",
      },
    ],
  };
  const page = (tab, shown = base) =>
    s.renderToStaticMarkup(
      h(
        s.DjinnProvider,
        {
          djinn: s.createDjinn(
            s.createRouterTransport(() => {}),
            10,
          ),
        },
        h(s.ProjectPage, {
          project: p1,
          initialTab: tab,
          initialShown: shown,
          initialSkills: [],
        }),
      ),
    );
  const general = page("general");
  assert.deepEqual(
    [...general.matchAll(/role="tab"[^>]*>([^<]+)/g)].map((m) => m[1]),
    [
      "General",
      "Worker defaults",
      "Gates and checks",
      "Integration and push",
      "Workers' brief",
      "Skills",
      "Permissions",
      "Changes on main",
    ].map((l) => l.replace("'", "&#x27;")),
  );
  // C9: the install after a push is optional, off without a command, and says how to turn it on or off.
  assert.match(
    general,
    /Install after a push<span class="badge muted">optional<\/span><span class="badge muted" data-install="off">off<\/span>/,
  );
  assert.match(general, /Off: nothing is proposed after a push/);
  const on = page("general", {
    ...base,
    settings: base.settings.map((x) =>
      x.name === "install"
        ? {
            ...x,
            value: "go tool task install",
            source: s.SettingSource.REPOSITORY,
            repository: "go tool task install",
          }
        : x,
    ),
  });
  assert.match(on, /<span class="badge" data-install="on">on<\/span>/);
  assert.match(general, /Prepare<span class="badge muted">required<\/span>/);

  // C10: the checks come from djinn.yaml; no settings.txtpb is named on the page, whatever its tab.
  const gates = page("gates");
  assert.match(
    gates,
    /<h3>Checks<span class="config-from">djinn\.yaml<\/span><\/h3>/,
  );
  for (const tab of s.PROJECT_TABS ?? ["general", "gates", "permissions"]) {
    const text = page(tab).replace(/title="[^"]*"/g, "");
    assert.doesNotMatch(text, /settings\.txtpb/, tab);
  }

  // C12: where permissions.txtpb applies, for each agent, and for the watchers and serves Djinn runs itself.
  const perms = page("permissions");
  assert.match(perms, /\.agents\/permissions\.txtpb/);
  for (const agent of ["Claude", "Codex", "Antigravity", "Djinn itself"])
    assert.match(perms, new RegExp(`<th scope="row">${agent}</th>`));
  assert.match(perms, /Not applied: a question worker/);
  assert.match(perms, /<code>git push<\/code>/);
  assert.match(perms, /<code>gh pr checks<\/code>/);
  assert.match(perms, /Serve commands you allow/);

  // The brief: the instructions by kind in three layers (W114, Q70 B), then what Djinn adds from the settings.
  const brief = page("brief");
  assert.match(brief, /djinn gate run lint -- go tool task lint/);
  assert.doesNotMatch(brief, /AGENTS\.md/);
  assert.deepEqual(
    [...brief.matchAll(/data-instruction="([a-z]+)"/g)].map((m) => m[1]),
    ["general", "work", "investigation", "mockup", "ifrit"],
  );
  const kind = (name) => {
    const start = brief.indexOf(`data-instruction="${name}"`);
    return brief.slice(start, brief.indexOf("</tbody>", start));
  };
  // One kind, three layers: the Circle's and the repository's struck under yours, which is retained.
  const mockup = kind("mockup");
  assert.match(
    mockup,
    /data-side="machine"><span class="instruction-text setting-struck">Light first\.<\/span>/,
  );
  assert.match(
    mockup,
    /data-side="repository"><span class="instruction-text setting-struck">Both themes\.<\/span>/,
  );
  assert.match(
    mockup,
    /data-side="local"><span class="instruction-text">Dark first\.<\/span>/,
  );
  assert.match(mockup, />edit mine</);
  assert.match(
    mockup,
    /Dark first\.<\/span><span class="config-from"[^>]*>your file</,
  );
  // The Circle's alone is retained from the Circle; a kind no layer sets takes the general text, and says so.
  assert.match(kind("ifrit"), />the Summoning Circle</);
  assert.match(kind("ifrit"), />set mine</);
  const work = kind("work");
  assert.match(work, /data-side="machine"><span class="setting-absent">absent/);
  assert.match(
    work,
    /Run the tasks, not the tools\.<\/span><span class="config-from" data-general="">the general text</,
  );
  // The instructions come before what Djinn adds.
  assert.ok(
    brief.indexOf("Instructions by kind of task") <
      brief.indexOf("What Djinn adds to each worker&#x27;s first prompt"),
  );
});
