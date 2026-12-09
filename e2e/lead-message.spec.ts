// Writing to the lead from a wish: the centred workspace pill unfolds into a box whose text Djinn types in the one
// lead's terminal (LeadService.Tell), about the wish, as the developer would. Refused while the lead does not run, the
// pill keeps the text and offers to start the lead. The lead is the fake claude of global-setup.ts, which repeats what
// it reads: no model is called.
import { expect, test } from "./test";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

import {
  dropLead,
  leadFolder,
  leadJournal,
  leadRows as rows,
  setLead,
  useTerminalLead,
} from "./lead";

const binary = path.resolve(
  __dirname,
  "../bin/djinn-e2e" + (process.platform === "win32" ? ".exe" : ""),
);
// Not the session of another spec: one session runs in one terminal.
const session = "6f1c2d3e-4a5b-4c6d-8e7f-9a0b1c2d3e4f";

function djinn(...args: string[]): string {
  return execFileSync(binary, args, {
    env: { ...process.env, DJINN_HOME: process.env.DJINN_E2E_HOME },
    encoding: "utf8",
  });
}

test.skip(process.platform === "win32", "the fake claude is a shell script");

// Before too: the events earlier specs of this djinn left waiting for the lead make Djinn type a reminder in its
// terminal, which reopens the lead recorded below, and the refusal expected first never comes (W246: red with the
// workers' order). dropLead hangs the lead up and acknowledges them.
test.beforeEach(dropLead);
test.afterEach(dropLead);

test("a word written in the pill reaches the lead's terminal", async ({
  page,
}) => {
  useTerminalLead();
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  // Three wishes at a time: the earlier specs' wishes make way.
  const listed = JSON.parse(djinn("wish", "list", "--json")).wishes ?? [];
  for (const w of listed.filter(
    (w: { state: string }) => w.state === "WISH_STATE_ACTIVE",
  ))
    djinn("wish", "pause", w.id);
  const folder = leadFolder("tell-");
  const title = "Talk to the lead";
  const wishId = JSON.parse(djinn("wish", "make", title, "--json")).wish
    .id as string;
  setLead(session, folder);
  try {
    await page.goto(process.env.DJINN_URL!);
    await page.locator(".wish-nav").filter({ hasText: title }).click();

    // The shortcut opens the pill into its box, as wide as the pill.
    const toggle = page.getByRole("button", { name: "Write to the Djinn" });
    await expect(toggle).toBeVisible();
    await page.screenshot({ path: "test-results/e2e/lead-message-pill.png" });
    await toggle.focus();
    await page.keyboard.press(
      process.platform === "darwin" ? "Meta+I" : "Control+I",
    );
    const panel = page.getByRole("dialog", { name: "To the Djinn" });
    const box = panel.getByLabel(
      "A word for the Djinn about this wish, as if typed in its terminal",
    );
    await expect(box).toBeFocused();
    const action = page.locator(".workspace-action-lead");
    await expect
      .poll(async () => {
        const actionBox = await action.boundingBox();
        const shellBox = await panel.boundingBox();
        return actionBox && shellBox
          ? Math.abs(shellBox.width - actionBox.width)
          : Number.POSITIVE_INFINITY;
      })
      .toBeLessThan(2);
    await expect(panel).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    await expect(box).toHaveCSS("resize", "none");
    await expect(box).toHaveCSS("font-size", "12px");
    await expect
      .poll(() =>
        box.evaluate((element) => getComputedStyle(element).fontFamily),
      )
      .toMatch(/DM Sans|sans-serif/);

    // The lead does not run: the text is refused and stays, and the pill offers to start the lead.
    await box.fill("Too early");
    await box.press("Enter");
    await expect(panel.getByRole("alert")).toContainText("djinn lead resume");
    await expect(box).toHaveValue("Too early");
    const start = panel.getByRole("button", { name: "Start the Djinn" });
    await start.click();
    await expect(
      rows(page, `fake-claude --resume ${session} in ${folder}`),
    ).toHaveCount(1, { timeout: 10_000 });
    await expect(panel.getByRole("alert")).toHaveCount(0);

    // Escape keeps an unfinished draft and gives the focus back to the pill.
    await box.fill("Draft stays");
    await box.press("Escape");
    await expect(panel).toHaveCount(0);
    await expect(toggle).toBeFocused();
    await toggle.press("Enter");
    await expect(box).toHaveValue("Draft stays");

    // Shift+Enter breaks the line and the box grows; Enter sends the whole text, and the box shrinks back.
    await box.fill("Hello");
    const oneLineHeight = await box.evaluate(
      (element) => element.getBoundingClientRect().height,
    );
    await box.press("Shift+Enter");
    await box.pressSequentially("lead");
    await expect(box).toHaveValue("Hello\nlead");
    await expect
      .poll(() =>
        box.evaluate((element) => element.getBoundingClientRect().height),
      )
      .toBeGreaterThan(oneLineHeight);
    const multilineHeight = await box.evaluate(
      (element) => element.getBoundingClientRect().height,
    );
    await box.press("Enter");
    await expect(box).toHaveValue("");
    await expect
      .poll(() =>
        box.evaluate((element) => element.getBoundingClientRect().height),
      )
      .toBeLessThan(multilineHeight);
    await expect(panel.getByRole("status")).toContainText("Sent");
    await page.screenshot({ path: "test-results/e2e/lead-message-box.png" });
    // The fake lead takes no paste: the lines come joined by a space, after the wish they are about.
    await expect(rows(page, "Hello lead").first()).toBeVisible({
      timeout: 10_000,
    });
    await expect(rows(page, `About wish ${title}`).first()).toBeVisible();

    // Escape folds the box.
    await box.press("Escape");
    await expect(panel).toHaveCount(0);
    await expect(toggle).toBeFocused();
    expect(errors).toEqual([]);
  } finally {
    djinn("wish", "delete", wishId);
  }
});

// W551: the box lost its focus and stayed open, so the shortcut found it open and gave it no focus back. Focus out now
// folds it, the draft kept: the shortcut always opens it focused.
test("the box folds when the focus leaves it, and the shortcut opens it focused", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  const listed = JSON.parse(djinn("wish", "list", "--json")).wishes ?? [];
  for (const w of listed.filter(
    (w: { state: string }) => w.state === "WISH_STATE_ACTIVE",
  ))
    djinn("wish", "pause", w.id);
  const title = "Fold the box";
  const wishId = JSON.parse(djinn("wish", "make", title, "--json")).wish
    .id as string;
  const shortcut = process.platform === "darwin" ? "Meta+I" : "Control+I";
  try {
    await page.goto(process.env.DJINN_URL!);
    await page.locator(".wish-nav").filter({ hasText: title }).click();
    const toggle = page.getByRole("button", { name: "Write to the Djinn" });
    await expect(toggle).toBeVisible();
    const panel = page.getByRole("dialog", { name: "To the Djinn" });
    const box = panel.getByLabel(
      "A word for the Djinn about this wish, as if typed in its terminal",
    );

    await page.keyboard.press(shortcut);
    await expect(box).toBeFocused();
    await box.fill("Half a thought");

    // A click inside the box, off its text, keeps it open; the shortcut gives the focus back to its text.
    const form = await panel.locator("form").boundingBox();
    expect(form).not.toBeNull();
    await page.mouse.click(form!.x + 8, form!.y + form!.height / 2);
    await expect(panel).toBeVisible();
    await page.keyboard.press(shortcut);
    await expect(box).toBeFocused();

    // A click elsewhere folds it, and leaves the focus where it went.
    const panelBox = await panel.boundingBox();
    expect(panelBox).not.toBeNull();
    await page.mouse.click(panelBox!.x + panelBox!.width / 2, panelBox!.y - 40);
    await expect(panel).toHaveCount(0);
    await expect(toggle).toBeVisible();
    await expect(toggle).not.toBeFocused();

    // The shortcut opens it again, focused, with the draft.
    await page.keyboard.press(shortcut);
    await expect(box).toBeFocused();
    await expect(box).toHaveValue("Half a thought");

    // The focus moving away by the keyboard folds it too.
    // Back past the box's own buttons, if any, to the page before it.
    for (let i = 0; i < 3 && (await panel.count()) > 0; i++)
      await page.keyboard.press("Shift+Tab");
    await expect(panel).toHaveCount(0);
    await page.keyboard.press(shortcut);
    await expect(box).toBeFocused();
    await expect(box).toHaveValue("Half a thought");
    await box.press("Enter");
    await expect(panel.getByRole("status")).toContainText("Sent");
    await expect
      .poll(() => leadJournal(wishId).flatMap((b) => b.events ?? []), {
        timeout: 15_000,
      })
      .toContain(`[${title}] message: Half a thought`);
    expect(errors).toEqual([]);
  } finally {
    djinn("wish", "delete", wishId);
  }
});

// L143, the media driver: a BMP dropped on the folded pill opens it under a veil, becomes a PNG chip with its pixels, and
// the same image dropped again is said, not joined twice; sent, the wish keeps the PNG and its copy for the agents, at
// most 1568 pixels on its longer side.
test("an image dropped on the pill is joined once, as a PNG with a copy for the agents", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  const listed = JSON.parse(djinn("wish", "list", "--json")).wishes ?? [];
  for (const w of listed.filter(
    (w: { state: string }) => w.state === "WISH_STATE_ACTIVE",
  ))
    djinn("wish", "pause", w.id);
  useTerminalLead();
  const folder = leadFolder("drop-");
  const title = "Drop a screenshot";
  const wishId = JSON.parse(djinn("wish", "make", title, "--json")).wish
    .id as string;
  const dropSession = "7a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d";
  setLead(dropSession, folder);
  try {
    await page.goto(process.env.DJINN_URL!);
    await page.locator(".wish-nav").filter({ hasText: title }).click();
    const toggle = page.getByRole("button", { name: "Write to the Djinn" });
    await expect(toggle).toBeVisible();
    // A 24-bit BMP of 2000 by 1000 pixels, made in the page: no file on disk.
    const bmp = await page.evaluateHandle(() => {
      const [w, h] = [2000, 1000];
      const row = w * 3;
      const size = 54 + row * h;
      const bytes = new Uint8Array(size);
      const view = new DataView(bytes.buffer);
      bytes.set([0x42, 0x4d]);
      view.setUint32(2, size, true);
      view.setUint32(10, 54, true);
      view.setUint32(14, 40, true);
      view.setInt32(18, w, true);
      view.setInt32(22, h, true);
      view.setUint16(26, 1, true);
      view.setUint16(28, 24, true);
      for (let i = 54; i < size; i += 3)
        bytes.set([200, 120, (i / 7) & 255], i);
      const data = new DataTransfer();
      data.items.add(new File([bytes], "scan.bmp", { type: "image/bmp" }));
      return data;
    });
    const pill = page.locator(".lead-message");
    await pill.dispatchEvent("dragenter", { dataTransfer: bmp });
    const panel = page.getByRole("dialog", { name: "To the Djinn" });
    await expect(panel).toBeVisible();
    await expect(panel.locator(".lead-drop")).toContainText("Drop to attach");
    await expect(panel.locator(".lead-drop")).toContainText("1 image");
    // The pill has unfolded once the box is as wide as it, and stays so.
    const action = page.locator(".workspace-action-lead");
    await expect
      .poll(async () => {
        const [a, b] = [await action.boundingBox(), await panel.boundingBox()];
        return a && b && b.width > 300 ? Math.abs(a.width - b.width) : 999;
      })
      .toBeLessThan(2);
    await page.screenshot({ path: "test-results/e2e/lead-message-drop.png" });
    await pill.dispatchEvent("drop", { dataTransfer: bmp });
    await expect(panel.locator(".lead-drop")).toHaveCount(0);
    const chip = panel.locator(".lead-file");
    await expect(chip).toHaveCount(1);
    await expect(chip.locator(".lead-file-name")).toHaveText("scan.png");
    await expect(chip.locator(".lead-file-size")).toContainText("2000×1000");
    await expect(chip.locator("img.lead-file-thumb")).toHaveCount(1);
    await expect(panel.locator(".lead-files-count")).toHaveText(
      "1 / 10 · up to 20 MB each",
    );
    await expect(
      panel.getByRole("button", { name: "Attach files" }),
    ).toBeVisible();

    await pill.dispatchEvent("dragenter", { dataTransfer: bmp });
    await pill.dispatchEvent("drop", { dataTransfer: bmp });
    await expect(panel.getByRole("alert")).toContainText(
      "Already attached: scan.png (same content).",
    );
    await expect(chip).toHaveCount(1);
    await page.screenshot({ path: "test-results/e2e/lead-message-files.png" });

    // The image alone goes to the Djinn. The specs that run beside this one share settings.json, and may leave the
    // lead driven: then the message is an event at once; otherwise the lead, not running, refuses it until started.
    const send = panel.getByRole("button", { name: "Send to the Djinn" });
    await send.click();
    const refused = panel
      .getByRole("alert")
      .filter({ hasText: "djinn lead resume" });
    await expect
      .poll(async () =>
        (await chip.count()) === 0
          ? "sent"
          : (await refused.count()) > 0
            ? "refused"
            : "",
      )
      .not.toBe("");
    if ((await chip.count()) > 0) {
      await panel.getByRole("button", { name: "Start the Djinn" }).click();
      await expect(
        rows(page, `fake-claude --resume ${dropSession} in ${folder}`),
      ).toHaveCount(1, { timeout: 10_000 });
      await send.click();
    }
    await expect(chip).toHaveCount(0);
    const files = path.join(
      process.env.DJINN_E2E_HOME!,
      "wishes",
      wishId,
      "files",
    );
    const kept = fs.readdirSync(files).sort();
    expect(kept).toHaveLength(3);
    expect(kept[0]).toMatch(/-scan-agent\.png$/);
    expect(kept[1]).toMatch(/-scan\.png$/);
    expect(kept[2]).toBe("index.json");
    expect(
      JSON.parse(fs.readFileSync(path.join(files, "index.json"), "utf8")),
    ).toMatchObject({ [kept[1]]: { agent: kept[0] } });
    // A PNG's width and height are in its header, after its signature and the IHDR chunk's length and type.
    const pixels = (name: string) => {
      const head = fs.readFileSync(path.join(files, name)).subarray(16, 24);
      return [head.readUInt32BE(0), head.readUInt32BE(4)];
    };
    expect(pixels(kept[1])).toEqual([2000, 1000]);
    expect(pixels(kept[0])).toEqual([1568, 784]);
    expect(errors).toEqual([]);
  } finally {
    djinn("wish", "delete", wishId);
  }
  // The wish's files go with it.
  expect(
    fs.existsSync(path.join(process.env.DJINN_E2E_HOME!, "wishes", wishId)),
  ).toBe(false);
});
