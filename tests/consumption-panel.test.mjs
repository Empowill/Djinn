// The resources panel (src/consumption-panel.tsx, src/resource-chart.tsx): the machine's charts, each worker. Run with
// `go tool task test-ui`.
import test from "node:test";
import assert from "node:assert/strict";

import { resources, screens } from "./screens.mjs";

const { s, h, live } = await screens();
const { t0, at, longTitle, resourceData } = resources(s);

const resourceTask = {
  id: "task-w1",
  wishId: "wish-1",
  projectId: "p1",
  code: "W1",
  title: longTitle,
  status: s.TaskStatus.RUNNING,
  provider: s.Provider.CLAUDE,
  model: "claude-opus-5-5",
  startTime: at(t0),
  firstStartTime: at(t0),
  runs: [{ startTime: at(t0) }],
  turns: { run: 37, limit: 500, total: 412 },
  usage: { inputTokens: 10n, outputTokens: 2000n, costUsd: 1.25 },
};

test("the resources panel: the machine's charts, each worker's title line in full with its facts and charts, its gate a link to the Gates tab", () => {
  const props = {
    initialData: resourceData(),
    tasks: new Map([["task-w1", resourceTask]]),
    projects: [
      { id: "p1", name: "djinn" },
      { id: "p2", name: "old-project" },
    ],
    onGate: () => {},
  };
  const resourcesHtml = s.renderToStaticMarkup(h(s.ConsumptionPanel, props));
  const html = resourcesHtml;

  // The header: the ranges, up to a week, the one shown pressed.
  assert.match(html, /class="consumption-panel-heading">Resource consumption</);
  assert.match(html, /aria-pressed="true">30 min<\/button>/);
  for (const range of ["10 min", "2 h", "24 h", "7 days"])
    assert.match(html, new RegExp(`aria-pressed="false">${range}</button>`));

  // Two tabs, the gates gone to their own tab of the Hourglass.
  assert.match(
    html,
    /id="consumption-tab-resources"[^>]*>Resources<\/button><button type="button" role="tab" id="consumption-tab-disk"/,
  );
  assert.doesNotMatch(html, /consumption-tab-gates/);
  // The machine: CPU out of 100% and memory against the machine's, both labelled, the load limit too.
  for (const tabHtml of [resourcesHtml]) {
    assert.match(
      tabHtml,
      /<section class="resource-machine" aria-label="Machine">/,
    );
    assert.match(tabHtml, /8 cores · 16 GB/);
    assert.match(tabHtml, /now 62% · peak 62%/);
    assert.match(tabHtml, /5 GB of 16 GB/);
    assert.match(tabHtml, /class="resource-chart-ref-label"[^>]*>max 16 GB</);
    assert.match(
      tabHtml,
      /class="resource-chart-ref-label"[^>]*>load limit 80%</,
    );
    assert.match(
      tabHtml,
      /class="resource-chart-ref-label"[^>]*>load limit 12 GB</,
    );
    assert.match(tabHtml, /class="resource-chart-tick"[^>]*>100%</);
  }
  // Djinn apart: with everything it started, dashed, and its own process alone, dotted, both named.
  assert.match(
    resourcesHtml,
    /Dashed: Djinn with everything it started \(window, the Djinn&#x27;s agent, workers, gates\)/,
  );
  assert.match(
    resourcesHtml,
    /Dotted: Djinn&#x27;s own process alone \(djinn up\)/,
  );
  assert.match(resourcesHtml, /<path class="resource-chart-extra dash" d="M/);
  assert.match(resourcesHtml, /<path class="resource-chart-extra dot" d="M/);
  // Times under each chart: a few ticks of the clock.
  const ticks = [
    ...resourcesHtml.matchAll(
      /class="resource-chart-tick"[^>]*>(\d\d?:\d\d( [AP]M)?)</g,
    ),
  ];
  assert.ok(
    ticks.length >= 3 * 6,
    `time ticks under the six charts: ${ticks.length}`,
  );
  // The gates held are no longer drawn under the machine: the Gates tab has them.
  assert.doesNotMatch(html, /Gate lint \(djinn\)/);

  // Worker heatmaps: CPU and memory side by side, no switch.
  assert.doesNotMatch(resourcesHtml, /resource-heatmap-switch/);
  assert.match(
    resourcesHtml,
    /<div class="resource-heatmap-group cpu" role="group" aria-label="CPU"><span class="resource-heatmap-label">CPU<\/span>/,
  );
  assert.match(
    resourcesHtml,
    /<div class="resource-heatmap-group memory" role="group" aria-label="Memory"><span class="resource-heatmap-label">Memory<\/span>/,
  );
  assert.match(
    resourcesHtml,
    /class="resource-heatmap-cell cpu "[^>]*aria-label="W1: 75\.4%"/,
  );
  assert.match(
    resourcesHtml,
    /class="resource-heatmap-cell memory "[^>]*aria-label="W1: 60 MB"/,
  );

  // A worker: the title line holds its code, its agent and the whole title, never cut.
  const w1 = html.slice(
    html.indexOf('aria-label="W1 '),
    html.indexOf('aria-label="W2 '),
  );
  assert.match(
    w1,
    /<h4 class="resource-worker-title"><span class="agent-code">W1<\/span><span class="provider-badge provider-claude">claude<\/span><span class="resource-worker-name">Make the flying carpet&#x27;s resources read at a glance: [^<]*larger charts<\/span>/,
  );
  assert.doesNotMatch(w1, /…<\/span>/);
  // Its link to the task in its wish: a small eye on the title line.
  assert.match(
    w1,
    /<button class="icon-button resource-worker-open" type="button" aria-label="Open W1 in its wish"><svg/,
  );
  // The facts of its job, from its task.
  assert.match(w1, /<dt>Project<\/dt><dd>djinn<\/dd>/);
  assert.match(w1, /<dt>Turns<\/dt><dd><span class="task-turns"/);
  // Its turns over its whole life first, its run against its limit beside them.
  assert.match(w1, /<\/svg>412<span class="task-turns-run">37\/500<\/span>/);
  assert.match(w1, /<dt>Spent<\/dt>/);
  // The gate it held leads to the Gates tab.
  assert.match(
    w1,
    /<dt>Gate<\/dt><dd><button type="button" class="text-link resource-worker-gate" title="See gate lint in the Gates tab">held 13m20s, once<\/button><\/dd>/,
  );
  assert.match(w1, /<dt>CPU<\/dt><dd>now 75\.4% · peak 85%<\/dd>/);
  // Its CPU and memory over time, larger, with the gate it held behind.
  assert.equal(
    (w1.match(/<figure class="resource-chart cpu">/g) ?? []).length,
    1,
  );
  assert.equal(
    (w1.match(/<figure class="resource-chart memory">/g) ?? []).length,
    1,
  );
  assert.match(w1, /<svg class="resource-chart-svg" width="480" height="190"/);
  assert.match(w1, /class="resource-chart-gate"/);
  // One scale for every worker: W1's CPU axis reaches W2's 140% peak, its memory axis W2's 128 MB.
  assert.match(html, /Every worker&#x27;s charts share one scale/);
  const w1Cpu = w1.slice(w1.indexOf('<figure class="resource-chart cpu">'));
  assert.match(w1Cpu, /class="resource-chart-tick"[^>]*>150%</);
  const w1Memory = w1.slice(
    w1.indexOf('<figure class="resource-chart memory">'),
  );
  assert.match(w1Memory, /class="resource-chart-tick"[^>]*>192 MB</);
  assert.match(
    w1,
    /role="group" aria-roledescription="chart" aria-label="CPU \(100% is one core\): now 75\.4% · peak 85%"/,
  );
  // A paused worker says so; without its task, the facts the series give.
  const w2 = html.slice(html.indexOf('aria-label="W2 '));
  assert.match(
    w2,
    /class="resource-worker is-paused"|resource-worker-paused">paused</,
  );
  assert.match(w2, /<dt>CPU<\/dt><dd>now 135\.2% · peak 140%<\/dd>/);
});

test("a chart says the value under the pointer and at the arrow keys, and keeps it as new samples come", () => {
  const points = [
    { t: 0, v: 10 },
    { t: 60_000, v: 95 },
    { t: 120_000, v: 20 },
  ];
  const chart = live(s.ResourceChart, {
    title: "CPU",
    unit: "cpu",
    summary: "now 20%",
    points,
    tMin: 0,
    tMax: 120_000,
    top: 100,
  });
  const plot = () => chart.one("resource-chart-plot");
  assert.equal(plot().tabIndex, 0);
  assert.equal(plot().role, "group");
  assert.doesNotMatch(chart.html(), /resource-chart-readout/);
  // The pointer at the middle of the plot (56 px of axis, 410 px of plot): the peak at one minute.
  const box = { getBoundingClientRect: () => ({ left: 0 }) };
  plot().onPointerMove({ clientX: 56 + 205, currentTarget: box });
  let html = chart.html();
  assert.match(html, /class="resource-chart-cursor"/);
  assert.match(html, /<strong>CPU 95%<\/strong>/);
  assert.match(html, /aria-live="polite">[^<]*CPU 95%</);
  // The keys walk the samples.
  const key = (k) => plot().onKeyDown({ key: k, preventDefault() {} });
  key("ArrowRight");
  assert.match(chart.html(), /<strong>CPU 20%<\/strong>/);
  key("Home");
  assert.match(chart.html(), /<strong>CPU 10%<\/strong>/);
  key("ArrowRight");
  assert.match(chart.html(), /<strong>CPU 95%<\/strong>/);
  // A new sample: the chart grows, the point shown stays the one chosen.
  chart.update({
    points: [...points, { t: 180_000, v: 55 }],
    tMax: 180_000,
    summary: "now 55%",
  });
  html = chart.html();
  assert.match(html, /<strong>CPU 95%<\/strong>/);
  assert.match(html, /aria-label="CPU: now 55%"/);
  key("End");
  assert.match(chart.html(), /<strong>CPU 55%<\/strong>/);
  // The pointer leaves: the readout goes, the last sample marked.
  plot().onPointerLeave();
  html = chart.html();
  assert.doesNotMatch(html, /resource-chart-readout/);
  assert.match(html, /<circle class="resource-chart-dot"/);

  // Memory says GB and its share of the machine.
  const memory = live(s.ResourceChart, {
    title: "Memory",
    unit: "memory",
    summary: "",
    points: [{ t: 0, v: 4 * 1024 ** 3 }],
    tMin: 0,
    tMax: 60_000,
    top: 16 * 1024 ** 3,
    memoryTotal: 16 * 1024 ** 3,
  });
  memory
    .one("resource-chart-plot")
    .onKeyDown({ key: "End", preventDefault() {} });
  assert.match(
    memory.html(),
    /<strong>Memory 4 GB · 25% of the machine<\/strong>/,
  );
});

test("a worker's eye opens its task in its wish, through the window's focus", () => {
  const opened = [];
  const row = live(s.WorkerRow, {
    worker: resourceData().workers[0],
    memoryTotal: 0,
    tMin: 0,
    tMax: 1,
    onOpen: (wishId, taskId) => opened.push([wishId, taskId]),
  });
  const eye = row.one("resource-worker-open");
  assert.equal(eye.label, "Open W1 in its wish");
  eye.onClick();
  assert.deepEqual(opened, [["wish-1", "task-w1"]]);
  // The window's focus takes it to the Tasks tab, where the task's card shows.
  assert.equal(s.tabOf("task-task-w1"), "tasks");
});

test("the disk tab: whole-machine bar with guard marks, Machine items grouped by risk with cleanup commands and all-safe row, and Djinn folders with worker isolated Go caches", () => {
  const gib = 1024n ** 3n;
  const disk = {
    availableBytes: 394n * gib,
    totalBytes: 993n * gib,
    folders: [
      { path: "/home/dev/.cache/go-build", sizeBytes: 80n * gib },
      {
        path: "/home/dev/.config/djinn/projects/p1/worktrees",
        sizeBytes: 15n * gib,
      },
      { path: "/home/dev/.npm", sizeBytes: 2n * gib },
      { path: "/home/dev/.cache/ms-playwright", sizeBytes: 1n * gib },
      { path: "/home/dev/.config/djinn/logs", sizeBytes: 1n * gib },
      { path: "/home/dev/.config/djinn", sizeBytes: 16n * gib },
    ],
    items: [
      {
        kind: "go-build",
        path: "~/.cache/go-build",
        sizeBytes: 80n * gib,
        reclaimableBytes: 63n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "find ~/.cache/go-build -type f -mmin +360 -delete",
      },
      {
        kind: "go-isolated",
        path: "~/.cache/*-go-build",
        sizeBytes: 33n * gib,
        reclaimableBytes: 33n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "rm -rf ~/.cache/*-go-build",
        count: 9,
        djinn: true,
      },
      {
        kind: "go-mod",
        path: "~/go/pkg/mod",
        sizeBytes: 31n * gib,
        reclaimableBytes: 31n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "go clean -modcache",
      },
      {
        kind: "docker-builder",
        path: "docker builder",
        sizeBytes: 19n * gib,
        reclaimableBytes: 13n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "docker builder prune -f",
      },
      {
        kind: "docker-images",
        path: "docker images",
        sizeBytes: 16n * gib,
        reclaimableBytes: 7n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "docker image prune -a -f",
      },
      {
        kind: "jetbrains",
        path: "~/.cache/JetBrains",
        sizeBytes: 6n * gib,
        reclaimableBytes: 6n * gib,
        risk: s.DiskRisk.LOSS,
        command: "rm -rf ~/.cache/JetBrains",
      },
      {
        kind: "pnpm",
        path: "~/.local/share/pnpm + ~/.cache/pnpm",
        sizeBytes: 3n * gib,
        reclaimableUnknown: true,
        risk: s.DiskRisk.SAFE,
        command: "pnpm store prune",
      },
      {
        kind: "docker-volumes",
        path: "docker volume",
        sizeBytes: 3n * gib,
        reclaimableBytes: 1n * gib,
        risk: s.DiskRisk.LOSS,
        command: "docker volume prune -f",
      },
      {
        kind: "pip",
        path: "~/.cache/pip",
        sizeBytes: 3n * gib,
        reclaimableBytes: 3n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "pip cache purge",
      },
      {
        kind: "uv",
        path: "~/.cache/uv",
        sizeBytes: 2n * gib,
        reclaimableUnknown: true,
        risk: s.DiskRisk.SAFE,
        command: "uv cache prune",
      },
      {
        kind: "npm",
        path: "~/.npm",
        sizeBytes: 2n * gib,
        reclaimableBytes: 2n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "npm cache clean --force",
      },
    ],
  };

  const sec = live(s.DiskSection, { disk });
  let html = sec.html();

  // Whole-disk bar, guard marks, and legend.
  assert.match(html, /394 GB free of 993 GB/);
  assert.match(html, /aria-label="599 GB used of 993 GB"/);
  assert.match(html, /title="30 GB free: Go build cache trimmed"/);
  assert.match(html, /title="10 GB free: push checks held"/);
  assert.match(html, /Go 144 GB/);
  assert.match(html, /Docker 38 GB/);
  assert.match(html, /Djinn 16 GB/);
  assert.match(html, /Other caches 17 GB/);
  assert.match(html, /Not measured yet 384 GB/);
  assert.match(html, /Free 394 GB/);

  // Sub-tabs with their totals (Djinn 17 GB folders + 33 GB isolated Go caches = 50 GB; Machine = 165 GB).
  assert.match(html, /Djinn and its workers<\/span><b>50 GB<\/b>/);
  assert.match(html, /Machine<\/span><b>165 GB<\/b>/);

  // Machine tab: three risk groups (Safe, Rebuilds, Data loss) with totals and cleanup commands, plus all-safe row.
  assert.match(
    html,
    /Safe[\s\S]*?nothing is lost, nothing to redo[\s\S]*?frees \?/,
  );
  assert.match(
    html,
    /Rebuilds[\s\S]*?time or network on next use[\s\S]*?frees 119 GB/,
  );
  assert.match(
    html,
    /Data loss[\s\S]*?what is removed does not come back[\s\S]*?frees 7 GB/,
  );
  assert.match(
    html,
    /<code>find ~\/\.cache\/go-build -type f -mmin \+360 -delete<\/code>/,
  );
  assert.match(html, /<code>go clean -modcache<\/code>/);
  assert.match(html, /<code>docker builder prune -f<\/code>/);
  assert.match(html, /<code>docker volume prune -f<\/code>/);
  assert.match(
    html,
    /All “safe” at once<\/span><code>pnpm store prune &amp;&amp; uv cache prune<\/code>/,
  );

  // Switch to the Djinn tab: Djinn folders + isolated Go caches (9 folders) on the Djinn side, without duplicating go-build or npm.
  sec.all("resource-disk-subtab")[0].props.onClick();
  html = sec.html();
  assert.match(html, /\/home\/dev\/\.config\/djinn\/projects\/p1\/worktrees/);
  assert.match(html, /Isolated Go caches \(9 folders\)/);
  assert.match(html, /<code>rm -rf ~\/\.cache\/\*-go-build<\/code>/);
  assert.doesNotMatch(html, /\/home\/dev\/\.cache\/go-build/);
  assert.doesNotMatch(html, /\/home\/dev\/\.npm/);
  assert.match(
    html,
    /Djinn frees the worktree and scratch of a task done as it ends/,
  );
});

test("the disk tab names what fills the disk: worktrees split by what Djinn frees, the slow pass's home and system folders, a small unmeasured share", () => {
  const gib = 1024n ** 3n;
  const disk = {
    availableBytes: 171n * gib,
    totalBytes: 926n * gib,
    folders: [
      {
        path: "/home/dev/.config/djinn/projects/p1/worktrees",
        kind: "worktrees",
        project: "dolmen",
        sizeBytes: 120n * gib,
        integratedBytes: 100n * gib,
        count: 3,
        integratedCount: 2,
        cascadeBytes: 15n * gib,
        cascadeCount: 1,
      },
      { path: "/home/dev/.config/djinn", kind: "data", sizeBytes: 125n * gib },
      { path: "~/.cache/google-chrome", kind: "home", sizeBytes: 300n * gib },
      { path: "~/empowill", kind: "home", sizeBytes: 40n * gib },
      { path: "~", kind: "home", sizeBytes: 10n * gib, count: 12 },
      { path: "/var", kind: "system", sizeBytes: 23n * gib, partial: true },
    ],
    items: [
      {
        kind: "docker-images",
        path: "docker images",
        sizeBytes: 123n * gib,
        reclaimableBytes: 103n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "docker image prune -a -f",
      },
      {
        kind: "go-build",
        path: "~/.cache/go-build",
        sizeBytes: 92n * gib,
        reclaimableBytes: 80n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "find ~/.cache/go-build -type f -mmin +360 -delete",
      },
    ],
  };
  const sec = live(s.DiskSection, { disk });
  let html = sec.html();

  // 755 GB used: Go 92, Docker 123, Djinn 125 (the worktrees, and the data folder's 5 beside them), home 350,
  // system 23: 42 GB that no pass reads.
  assert.match(html, /Djinn 125 GB/);
  assert.match(html, /Home 350 GB/);
  assert.match(html, /System 23 GB/);
  assert.match(html, /Unmeasured 42 GB/);
  assert.match(html, /title="What no pass reads: folders only root reads/);
  assert.match(html, /Rest of the disk<\/span><b>373 GB<\/b>/);

  // Djinn's tab: the worktrees named by their project, with what the freeing pass frees by age, and on top by cascade.
  sec.all("resource-disk-subtab")[0].props.onClick();
  html = sec.html();
  assert.match(html, /Worktrees · dolmen/);
  assert.match(
    html,
    /100 GB still held by tasks done \(2 of 3 folders\) · 15 GB more once validated \(1\)/,
  );

  // The rest: each entry of the home, the small ones summed, the system folders, a partial walk a floor.
  sec.all("resource-disk-subtab")[2].props.onClick();
  html = sec.html();
  assert.match(html, /~\/\.cache\/google-chrome/);
  assert.match(html, /~\/empowill/);
  assert.match(html, /12 other entries of the home/);
  assert.match(html, /\/var/);
  assert.match(html, /≥ 23 GB/);
  assert.match(html, /Measured by a slow pass every 6 hours/);
});

test("the disk tab says when it measured, measures again on its button, and sums what Djinn frees of the tasks finished", () => {
  const gib = 1024n ** 3n;
  const folders = [
    {
      path: "/home/dev/.config/djinn/projects/p1/worktrees",
      kind: "worktrees",
      project: "dolmen",
      sizeBytes: 120n * gib,
      integratedBytes: 100n * gib,
      count: 3,
      integratedCount: 2,
    },
    {
      path: "/home/dev/.config/djinn/projects/p2/worktrees",
      kind: "worktrees",
      project: "djinn",
      sizeBytes: 30n * gib,
      integratedBytes: 20n * gib,
      count: 5,
      integratedCount: 4,
      partial: true,
    },
    {
      path: "/home/dev/.config/djinn/scratch/p1",
      kind: "scratch",
      project: "dolmen",
      sizeBytes: 10n * gib,
      integratedBytes: 6n * gib,
      count: 2,
      integratedCount: 1,
      cascadeBytes: 3n * gib,
      cascadeCount: 1,
    },
    { path: "/home/dev/.config/djinn/logs", kind: "logs", sizeBytes: 1n * gib },
  ];
  const disk = {
    availableBytes: 100n * gib,
    totalBytes: 500n * gib,
    folders,
    items: [],
    measureTime: {
      seconds: BigInt(new Date(2026, 10, 18, 14, 32).getTime() / 1000),
      nanos: 0,
    },
  };
  let asked = 0;
  const sec = live(s.DiskSection, { disk, onMeasure: () => asked++ });
  let html = sec.html();

  // The top says when it measured; the button measures again.
  assert.match(
    html,
    /<div class="resource-disk-measure"><span>Measured [^<]*Nov[^<]*:32[^<]*<\/span>/,
  );
  const button = sec.all("icon-button");
  assert.equal(button.length, 1);
  assert.equal(button[0].props.label, "Measure again now");
  assert.equal(button[0].props.disabled, false);

  // Djinn's tab: 7 folders of tasks done and integrated, 126 GB, a floor as one walk ran out of time; on top, the one
  // its azima or wish frees.
  assert.match(
    html,
    /Still held by tasks done, kept for changes not committed or commits saved nowhere else: 7 folders, ≥ 126 GB \(6 worktrees, 1 scratch\)\./,
  );
  assert.match(
    html,
    /On top, once their azima is validated or their wish granted, the other finished tasks: 1 folder, ≥ 3 GB\./,
  );

  // The click: the measure goes, the button waits for it.
  button[0].props.onClick();
  assert.equal(asked, 1);
  html = sec.html();
  assert.match(html, /<span>Measuring now…<\/span>/);
  assert.equal(sec.all("icon-button")[0].props.disabled, true);

  // Never measured: it says so; without onMeasure, no button; no task folder, no residue line.
  const bare = live(s.DiskSection, {
    disk: { ...disk, measureTime: undefined, folders: folders.slice(3) },
  });
  html = bare.html();
  assert.match(html, /No measure yet/);
  assert.equal(bare.all("icon-button").length, 0);
  assert.doesNotMatch(html, /Still held by tasks done|On top, once/);
});

test("the disk tab cleans the finished workers of every wish: a dry run counts, a one-line confirm removes, the result says what came back", async () => {
  const gib = 1024n ** 3n;
  const calls = [];
  const answers = {
    false: {
      dryRun: true,
      found: 5,
      cleaned: 4,
      freedBytes: 12n * gib,
      kept: [{ taskCode: "W9", changed: true }],
    },
    true: {
      dryRun: false,
      found: 5,
      cleaned: 4,
      freedBytes: 11n * gib,
      kept: [{ taskCode: "W9", changed: true }],
    },
  };
  const onClean = async (yes) => {
    calls.push(yes);
    return answers[yes];
  };
  const sec = live(s.CleanFinished, { onClean });

  // At rest: the button alone, nothing removed before a click.
  let html = sec.html();
  assert.match(html, />Clean finished workers</);
  assert.equal(sec.all("resource-clean-confirm").length, 0);

  // The click counts first, a dry run: never forced, never yes.
  sec.one("resource-clean-start").onClick();
  assert.match(sec.html(), /Counting the worktrees of finished workers…/);
  await sec.settle();
  assert.deepEqual(calls, [false]);
  html = sec.html();
  assert.match(
    html,
    /Remove the worktrees of 4 finished or cancelled workers, 12 GB\? Their branches stay\./,
  );
  assert.match(html, /1 stays: it holds work not committed or not pushed\./);
  assert.equal(sec.all("resource-clean-start").length, 0);

  // Cancel goes back to the button, nothing removed.
  sec.one("resource-clean-cancel").onClick();
  assert.equal(sec.all("resource-clean-start").length, 1);
  assert.deepEqual(calls, [false]);

  // Confirmed, it removes, then says how many went and the space freed.
  sec.one("resource-clean-start").onClick();
  await sec.settle();
  sec.one("resource-clean-confirm").onClick();
  assert.match(sec.html(), /Removing the worktrees of 4 finished workers…/);
  await sec.settle();
  assert.deepEqual(calls, [false, false, true]);
  html = sec.html();
  assert.match(html, /4 worktrees removed, 11 GB freed\./);
  assert.match(html, /1 stays/);
  assert.equal(sec.all("resource-clean-start").length, 1);

  // Nothing to clean: it says so, no confirm.
  const none = live(s.CleanFinished, {
    onClean: async () => ({ found: 0, cleaned: 0, freedBytes: 0n, kept: [] }),
  });
  none.one("resource-clean-start").onClick();
  await none.settle();
  assert.match(none.html(), /No finished worker holds a worktree to clean\./);
  assert.equal(none.all("resource-clean-confirm").length, 0);

  // A failure is said.
  const broken = live(s.CleanFinished, {
    onClean: async () => {
      throw new Error("permission_denied");
    },
  });
  broken.one("resource-clean-start").onClick();
  await broken.settle();
  assert.match(broken.html(), /The clean failed: permission_denied/);

  // In the disk tab, Djinn's view carries the button only when the panel can call the server.
  const disk = {
    availableBytes: 100n * gib,
    totalBytes: 500n * gib,
    folders: [
      {
        path: "/home/dev/.config/djinn/projects/p1/worktrees",
        kind: "worktrees",
        project: "dolmen",
        sizeBytes: 20n * gib,
      },
    ],
    items: [],
  };
  const withClean = live(s.DiskSection, { disk, onCleanFinished: onClean });
  assert.equal(withClean.all(s.CleanFinished).length, 1);
  assert.equal(live(s.DiskSection, { disk }).all(s.CleanFinished).length, 0);
});

test("the disk tab shows the clean of the finished workers above its sub-tabs, whichever is picked, and each sub-tab has its icon", () => {
  const gib = 1024n ** 3n;
  const disk = {
    availableBytes: 100n * gib,
    totalBytes: 500n * gib,
    folders: [
      {
        path: "/home/dev/.config/djinn/projects/p1/worktrees",
        kind: "worktrees",
        project: "dolmen",
        sizeBytes: 20n * gib,
      },
      { path: "/home/dev", kind: "home", sizeBytes: 90n * gib },
    ],
    items: [
      {
        kind: "go-build",
        path: "~/.cache/go-build",
        sizeBytes: 60n * gib,
        reclaimableBytes: 40n * gib,
        risk: s.DiskRisk.REBUILD,
        command: "go clean -cache",
      },
    ],
  };
  const sec = live(s.DiskSection, {
    disk,
    onCleanFinished: async () => ({ cleaned: 0, freedBytes: 0n, kept: [] }),
  });
  const tabs = sec.all("resource-disk-subtab");
  assert.equal(tabs.length, 3);
  // Each sub-tab carries its own icon before its name.
  assert.deepEqual(
    tabs.map(
      (tab) =>
        /class="lucide lucide-([a-z-]+)"/.exec(
          s.renderToStaticMarkup(tab),
        )?.[1],
    ),
    ["lamp", "computer", "folder-tree"],
  );
  // The button sits above the sub-tabs on each of them, the machine's first.
  for (const i of [1, 0, 2]) {
    if (i !== 1) sec.all("resource-disk-subtab")[i].props.onClick();
    assert.equal(
      sec.all("resource-disk-subtab")[i].props["aria-selected"],
      true,
    );
    assert.equal(sec.all(s.CleanFinished).length, 1);
    const html = sec.html();
    assert.ok(
      html.indexOf("resource-clean-start") <
        html.indexOf("resource-disk-subtabs"),
      "the button comes before the sub-tabs",
    );
  }
});
