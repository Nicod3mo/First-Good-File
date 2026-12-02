// @ts-check
import { expect, test } from "@playwright/test";
import { readFile, writeFile } from "node:fs/promises";

const DUPLICATE = "duplicate SKU 2001 (rows 5, 6)";
const MISSING_PACK = "units per case is missing";
const DEFAULT_INSTRUCTIONS = [
  "strip SKU- from SKU",
  "multiply cases by units per case",
  "reject duplicate SKUs",
  "show rejected rows first",
];

/** @param {import("@playwright/test").Page} page */
async function expectTotals(page, accepted, rejected, units) {
  await expect(page.locator("#accepted-count")).toHaveText(String(accepted));
  await expect(page.locator("#rejected-count")).toHaveText(String(rejected));
  await expect(page.locator("#total-units")).toHaveText(String(units));
}

/** @param {import("@playwright/test").Page} page */
async function rowOrder(page) {
  return page
    .locator("[data-row]")
    .evaluateAll((rows) => rows.map((row) => `${row.getAttribute("data-row")}:${row.getAttribute("data-disposition")}`));
}

/** The seeded demo: rows 2-4 accepted (12 + 12 + 8), rows 5-7 rejected first, with reasons. */
async function expectDemoReview(page) {
  await expectTotals(page, 3, 3, 32);
  for (const n of [2, 3, 4]) {
    await expect(page.locator(`[data-row="${n}"][data-disposition="accepted"]`)).toHaveCount(1);
  }
  for (const [n, reason] of [
    [5, DUPLICATE],
    [6, DUPLICATE],
    [7, MISSING_PACK],
  ]) {
    const card = page.locator(`[data-row="${n}"][data-disposition="rejected"]`);
    await expect(card).toHaveCount(1);
    await expect(card.locator("[data-reason]")).toHaveText([String(reason)]);
  }
  expect(await rowOrder(page)).toEqual([
    "5:rejected",
    "6:rejected",
    "7:rejected",
    "2:accepted",
    "3:accepted",
    "4:accepted",
  ]);
}

/** @param {import("@playwright/test").Page} page */
async function openDemo(page) {
  await page.goto("/");
  await page.getByRole("button", { name: "Load demo" }).click();
  await expectDemoReview(page);
}

/** Opens the row's editor and types a value; returns the row card. */
async function startEdit(page, row, field, value) {
  const card = page.locator(`[data-row="${row}"]`);
  await card.getByRole("button", { name: `Edit row ${row}` }).click();
  await card.locator(`input[data-field="${field}"]`).fill(value);
  return card;
}

/** Waits for the row move animation (Web Animations API) to finish. */
async function settle(page) {
  await page.waitForFunction(() => document.getAnimations().length === 0);
}

/** @param {import("@playwright/test").Page} page */
async function shot(page, testInfo, name) {
  await settle(page);
  await page.screenshot({ path: testInfo.outputPath(name), fullPage: true });
}

test("demo yields three accepted rows, 32 units and three traceable rejections", async ({ page }, testInfo) => {
  await openDemo(page);

  const sku = page.locator('[data-row="2"] [data-field="sku"]');
  await expect(sku.locator('[data-kind="original"]')).toContainText("SKU-1001");
  await expect(sku.locator('[data-kind="normalized"]')).toContainText("1001");
  await expect(page.locator('[data-row="7"] [data-field="units_per_case"] [data-kind="original"]')).toContainText(
    "blank",
  );

  await shot(page, testInfo, "01-demo.png");
});

test("recipe export and reimport keep the same counts, units and reasons", async ({ page }, testInfo) => {
  await openDemo(page);

  const downloadPromise = page.waitForEvent("download");
  await page.locator("#download-recipe").click();
  const download = await downloadPromise;
  const recipePath = testInfo.outputPath("first-good-file.recipe.json");
  await download.saveAs(recipePath);
  const recipe = JSON.parse(await readFile(recipePath, "utf8"));
  expect(recipe.version).toBe("first-good-file.recipe.v1");
  expect(recipe.bindings).toEqual({ sku: "Item Code", cases: "Cases", units_per_case: "Pack Size" });
  expect(recipe.instructions).toEqual(DEFAULT_INSTRUCTIONS);
  expect(recipe.steps).toHaveLength(4);

  // A fresh page, then a different recipe, so the reimport has something to restore.
  await page.reload();
  await expectTotals(page, 3, 3, 32);
  await page.locator("#instructions").fill("multiply cases by units per case");
  await page.locator("#apply-instructions").click();
  await expectTotals(page, 5, 1, 74);

  await page.locator("#recipe-file").setInputFiles(recipePath);
  await expectDemoReview(page);
  await expect(page.locator("#instructions")).toHaveValue(DEFAULT_INSTRUCTIONS.join("\n"));

  await shot(page, testInfo, "02-recipe-reimported.png");
});

test("changing the first case count to 3 yields 38 units", async ({ page }, testInfo) => {
  await openDemo(page);

  const card = await startEdit(page, 2, "cases", "3");
  await card.screenshot({ path: testInfo.outputPath("03a-editor-open.png") });
  await card.getByRole("button", { name: "Apply edit" }).click();

  await expectTotals(page, 3, 3, 38);
  const row = page.locator('[data-row="2"][data-disposition="accepted"]');
  await expect(row).toHaveCount(1);
  await expect(row.locator('[data-field="cases"] [data-kind="original"]')).toContainText("3");
  await expect(row.locator('[data-field="units"] [data-kind="normalized"]')).toContainText("18");
  await expect(row).toContainText("Edited");

  await shot(page, testInfo, "03-edit-row-2.png");
});

test("fixing the missing pack size moves row 7 to the accepted rows", async ({ page }, testInfo) => {
  await openDemo(page);

  const card = await startEdit(page, 7, "units_per_case", "8");
  await card.getByRole("button", { name: "Apply edit" }).click();

  // The row is animated (FLIP, Web Animations API) from its old place to its new section.
  await expect
    .poll(() =>
      page.evaluate(() =>
        document.getAnimations().some((animation) => {
          const target = animation.effect && "target" in animation.effect ? animation.effect.target : null;
          return target instanceof Element && target.getAttribute("data-row") === "7";
        }),
      ),
    )
    .toBe(true);
  await expectTotals(page, 4, 2, 64);
  await expect(page.locator('[data-section="accepted"] [data-row="7"][data-disposition="accepted"]')).toHaveCount(1);
  expect(await rowOrder(page)).toEqual(["5:rejected", "6:rejected", "2:accepted", "3:accepted", "4:accepted", "7:accepted"]);

  await shot(page, testInfo, "04-row-7-accepted.png");
});

test("an unknown instruction explains the supported forms", async ({ page, request }, testInfo) => {
  const capabilities = await (await request.get("/api/capabilities")).json();
  expect(capabilities.ai).toBe(false);
  await openDemo(page);

  await page.locator("#instructions").fill("strip SKU- from SKU\nsort by colour");
  await page.locator("#apply-instructions").click();

  const error = page.locator("#instruction-error");
  await expect(error).toBeVisible();
  await expect(error).toContainText("Line 2");
  await expect(error).toContainText("sort by colour");
  for (const entry of capabilities.grammar) {
    await expect(error).toContainText(entry.form);
  }
  // The previous recipe stays applied.
  await expectTotals(page, 3, 3, 32);

  await shot(page, testInfo, "05-unknown-instruction.png");
});

test("exports download accepted.csv and rejected.csv with three data rows each", async ({ page }, testInfo) => {
  await openDemo(page);

  const files = [
    ["#export-accepted", "accepted.csv", "sku,cases,units_per_case,units"],
    ["#export-rejected", "rejected.csv", "row,sku,cases,units_per_case,reason"],
  ];
  const contents = {};
  for (const [selector, filename, header] of files) {
    const downloadPromise = page.waitForEvent("download");
    await page.locator(selector).click();
    const download = await downloadPromise;
    expect(download.suggestedFilename()).toBe(filename);
    const path = testInfo.outputPath(filename);
    await download.saveAs(path);
    const text = await readFile(path, "utf8");
    const lines = text.split(/\r?\n/).filter((line) => line !== "");
    expect(lines[0]).toBe(header);
    expect(lines).toHaveLength(4);
    contents[filename] = text;
  }
  expect(contents["accepted.csv"]).toContain("1001,2,6,12");
  expect(contents["rejected.csv"]).toContain(DUPLICATE);
  expect(contents["rejected.csv"]).toContain(MISSING_PACK);
});

test("binding works with renamed headers", async ({ page }, testInfo) => {
  await openDemo(page);

  const csvPath = testInfo.outputPath("renamed.csv");
  await writeFile(
    csvPath,
    ["Notes,Per Case,Code,Boxes", "oat,6,SKU-1,2", "almond,4,SKU-2,3", "water,8,SKU-3,1", "olive,6,SKU-4,two", ""].join(
      "\n",
    ),
  );
  await page.locator("#csv-file").setInputFiles(csvPath);
  await expect(page.locator("#source-meta")).toContainText("renamed.csv");

  await page.locator("#bind-sku").selectOption("Code");
  await page.locator("#bind-cases").selectOption("Boxes");
  await page.locator("#bind-units_per_case").selectOption("Per Case");

  await expectTotals(page, 3, 1, 32);
  const rejected = page.locator('[data-row="5"][data-disposition="rejected"]');
  await expect(rejected.locator("[data-reason]")).toHaveText(["cases must be a whole number of 0 or more"]);
  await expect(page.locator('[data-row="2"] [data-field="sku"] [data-kind="normalized"]')).toContainText("1");

  await shot(page, testInfo, "06-renamed-headers.png");
});

test("the review fits a phone-width screen", async ({ page }, testInfo) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openDemo(page);

  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);

  await shot(page, testInfo, "07-phone.png");
});

test("free-form plans are previewed before they apply (model endpoint mocked)", async ({ page }, testInfo) => {
  // The public demo has no model key, so stand in for a private installation:
  // report ai=true and answer the AI endpoint locally. Applying still goes
  // through the real grammar endpoint and the engine.
  await page.route("**/api/capabilities", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), ai: true } });
  });
  let sent = null;
  await page.route("**/api/instructions/ai", async (route) => {
    sent = route.request().postDataJSON();
    await route.fulfill({
      json: {
        preview: {
          instructions: ["strip SKU- from SKU", "multiply cases by units per case"],
          steps: [
            { op: "strip_prefix", field: "sku", prefix: "SKU-" },
            { op: "multiply", left: "cases", right: "units_per_case", into: "units" },
          ],
        },
      },
    });
  });

  await openDemo(page);
  await page.locator("#ai-instruction").fill("drop the SKU- prefix and work out the units");
  await page.locator("#ai-preview").click();
  await expect(page.locator("#ai-plan")).toContainText("multiply cases by units per case");

  // Only the instruction and the column names leave the browser.
  expect(sent).toEqual({
    instruction: "drop the SKU- prefix and work out the units",
    columns: ["Item Code", "Description", "Cases", "Pack Size", "Warehouse"],
  });
  // Nothing changes until the plan is applied.
  await expectTotals(page, 3, 3, 32);

  await page.locator("#ai-apply").click();
  await expectTotals(page, 5, 1, 74);
  await expect(page.locator("#instructions")).toHaveValue(
    "strip SKU- from SKU\nmultiply cases by units per case",
  );

  await shot(page, testInfo, "08-ai-plan-applied.png");
});
