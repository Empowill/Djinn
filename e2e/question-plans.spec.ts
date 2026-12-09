// A question's option that launches a task once picked (decision Q25, W99), against the real djinn up --browser (see
// global-setup.ts): its card says so on one grey line under the option, Launches: its title and its azima, and nothing
// under an option without a plan. Rubbing the lamp on it without a note launches the task at once; the Decisions tab
// then links the answered question to the task it launched. The worker is the fake agent: no model is called. Every
// run makes fresh identifiers, so --repeat-each works on the same djinn. A screenshot of the card goes to
// test-results/e2e/.
import { expect, test } from "./test";
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { portable } from "./portable";

portable();

const shots = path.join(__dirname, "../test-results/e2e");
const binary = path.resolve(
  __dirname,
  "../bin/djinn-e2e" + (process.platform === "win32" ? ".exe" : ""),
);

function djinn(...args: string[]): string {
  return execFileSync(binary, args, {
    env: { ...process.env, DJINN_HOME: process.env.DJINN_E2E_HOME },
    encoding: "utf8",
  });
}

test("an option with a plan says what it launches; the answer launches it and links it", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  const title = `Plan the oil ${randomUUID().slice(0, 8)}`;
  const wishId = JSON.parse(djinn("wish", "make", title, "--json")).wish
    .id as string;
  try {
    const azima = JSON.parse(
      djinn(
        "task",
        "spawn",
        wishId,
        "--kind",
        "azima",
        "--title",
        "Lighting",
        "--json",
      ),
    ).task as { code: string };
    // A long title: the line stays one line, cut short.
    const planned =
      `Fill the lamp with olive oil ${"and trim the wick ".repeat(12)}`.trim();
    const file = path.join(
      fs.mkdtempSync(path.join(os.tmpdir(), "djinn-e2e-plans-")),
      "a.md",
    );
    fs.writeFileSync(
      file,
      `option: A\ntitle: ${planned}\npart-of: ${azima.code}\nprovider: fake\n\ntext filled\n`,
    );
    djinn(
      "question",
      "ask",
      "Which oil for the wick?",
      wishId,
      "--options",
      "Olive",
      "--options",
      "Paraffin",
      "--recommendation",
      "A: it smells better.",
      "--plan-file",
      file,
    );
    await page.goto(process.env.DJINN_URL!);
    await page.locator(".wish-nav").filter({ hasText: title }).click();

    const card = page
      .locator(".question-card")
      .filter({ hasText: "Which oil for the wick?" });
    const options = card.locator(".option");
    await expect(options).toHaveCount(2);
    const line = options.nth(0).locator(".option-plan");
    await expect(line).toHaveText(`Builds: ${planned}· ${azima.code} Lighting`);
    // The title is cut short, the azima never.
    await expect(line.locator(".option-plan-azima")).toBeInViewport({
      ratio: 1,
    });
    const azimaBox = await line.locator(".option-plan-azima").boundingBox();
    await expect(options.nth(1).locator(".option-plan")).toHaveCount(0);
    // One line, under the option's text, inside its box: cut short, the whole of it in its tooltip.
    const box = await line.boundingBox();
    expect(box!.height).toBeLessThanOrEqual(20);
    const option = await options.nth(0).boundingBox();
    expect(box!.x + box!.width).toBeLessThanOrEqual(
      option!.x + option!.width + 0.5,
    );
    expect(azimaBox!.x + azimaBox!.width).toBeLessThanOrEqual(
      box!.x + box!.width + 0.5,
    );
    await expect(line).toHaveAttribute(
      "title",
      `Builds: ${planned} · ${azima.code} Lighting`,
    );

    await card.screenshot({ path: path.join(shots, "question-plans.png") });

    // A plain answer on A launches its plan at once.
    await card.getByRole("button", { name: "Build", exact: true }).click();
    await expect(card).toHaveCount(0);
    const tab = page.getByRole("tab", { name: /^Decisions/ });
    await tab.click();
    const row = page
      .getByRole("tabpanel", { name: "Decisions" })
      .locator(".decision-row")
      .filter({ hasText: "Which oil for the wick?" });
    const launched = row.locator(".decision-launched");
    await expect(launched).toContainText("Launched as planned");
    await expect(launched.getByRole("link")).toHaveText(/^W\d+$/);
    // The launched task is on its own line, not again among the tasks it led to.
    await expect(row.locator(".decision-tasks")).toHaveCount(1);
    const code = (await launched.getByRole("link").textContent())!;
    await launched.getByRole("link").click();
    await expect(page.getByRole("tab", { name: /^Tasks/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    const task = page.locator(".wish-task").filter({ hasText: code });
    await expect(task).toHaveClass(/focused/);
    expect(errors).toEqual([]);
  } finally {
    djinn("wish", "pause", wishId);
  }
});

// W1570: an image dropped on the note of an answer joins it as a chip, as on Write to the Djinn; the answer then goes
// to the lead, its plan not launched even in one click, and Djinn keeps the image in the wish, named by the answer.
test("an image joined to the note goes with the answer, to the lead: its plan does not launch", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  const title = `Shoot the oil ${randomUUID().slice(0, 8)}`;
  const wishId = JSON.parse(djinn("wish", "make", title, "--json")).wish
    .id as string;
  try {
    const file = path.join(
      fs.mkdtempSync(path.join(os.tmpdir(), "djinn-e2e-plans-")),
      "a.md",
    );
    fs.writeFileSync(
      file,
      "option: A\ntitle: Fill the lamp\nprovider: fake\n\ntext filled\n",
    );
    const asked = JSON.parse(
      djinn(
        "question",
        "ask",
        "Which oil for the screenshot?",
        wishId,
        "--options",
        "Olive",
        "--options",
        "Paraffin",
        "--recommendation",
        "A: it smells better.",
        "--plan-file",
        file,
        "--json",
      ),
    ).question as { code: string };
    await page.goto(process.env.DJINN_URL!);
    await page.locator(".wish-nav").filter({ hasText: title }).click();
    const card = page
      .locator(".question-card")
      .filter({ hasText: "Which oil for the screenshot?" });
    const rub = card.locator(".lamp-rub");
    await expect(rub).toHaveText(/Build/);

    // A PNG of 40 by 20 pixels, made in the page: no file on disk.
    const png = await page.evaluateHandle(async () => {
      const canvas = document.createElement("canvas");
      canvas.width = 40;
      canvas.height = 20;
      const ctx = canvas.getContext("2d")!;
      ctx.fillStyle = "#c87814";
      ctx.fillRect(0, 0, 40, 20);
      const blob = await new Promise<Blob>((resolve) =>
        canvas.toBlob((b) => resolve(b!), "image/png"),
      );
      const data = new DataTransfer();
      data.items.add(new File([blob], "shot.png", { type: "image/png" }));
      return data;
    });
    const note = card.locator(".question-note");
    await note.dispatchEvent("dragenter", { dataTransfer: png });
    await expect(note.locator(".lead-drop")).toContainText("1 image");
    await note.dispatchEvent("drop", { dataTransfer: png });
    const chip = note.locator(".lead-file");
    await expect(chip).toHaveCount(1);
    await expect(chip.locator(".lead-file-name")).toHaveText("shot.png");
    await expect(chip.locator(".lead-file-size")).toContainText("40×20");
    await expect(
      card.getByRole("button", { name: "Attach files" }),
    ).toBeVisible();
    // A file counts as a note: the answer goes to the lead.
    await expect(rub).toHaveText(/To the lead/);
    await card.screenshot({
      path: path.join(shots, "question-note-files.png"),
    });

    await rub.click();
    await expect(card).toHaveCount(0);
    await expect
      .poll(
        () =>
          JSON.parse(
            djinn("question", "get", asked.code, "--wish-id", wishId, "--json"),
          ).question?.answer?.files?.[0] ?? "",
      )
      .toMatch(/^Files: .*-shot\.png \(image\/png, \d+ B, 40×20\)$/);
    const kept = fs.readdirSync(
      path.join(process.env.DJINN_E2E_HOME!, "wishes", wishId, "files"),
    );
    expect(kept.filter((name) => name.endsWith("-shot.png"))).toHaveLength(1);
    // Nothing launched: the plan waits for the lead.
    const tasks =
      JSON.parse(djinn("task", "list", "--wish-id", wishId, "--json")).tasks ??
      [];
    expect(tasks).toEqual([]);
    expect(errors).toEqual([]);
  } finally {
    djinn("wish", "pause", wishId);
  }
});
