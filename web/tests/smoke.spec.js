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

// Every page records Content-Security-Policy violations; each test ends
// by checking there were none (the server sends a strict policy).
test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    window.__cspViolations = [];
    document.addEventListener("securitypolicyviolation", (event) => {
      window.__cspViolations.push(`${event.effectiveDirective} blocked ${event.blockedURI || "inline code"}`);
    });
  });
});

test.afterEach(async ({ page }) => {
  const violations = await page.evaluate(() => window.__cspViolations ?? []).catch(() => []);
  expect(violations).toEqual([]);
});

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
  const response = await page.goto("/");
  expect(response?.headers()["content-security-policy"]).toContain("'wasm-unsafe-eval'");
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

  // Revert drops the edit: row 7 is judged on the file's blank pack size again.
  await page.locator('[data-row="7"]').getByRole("button", { name: "Revert row 7" }).click();
  await expectDemoReview(page);
  await expect(page.locator('[data-row="7"]')).not.toContainText("Edited");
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
    const raw = await readFile(path, "utf8");
    // Only rejected.csv, which people open in a spreadsheet, starts with a byte order mark.
    expect(raw.startsWith("﻿")).toBe(filename === "rejected.csv");
    const text = raw.replace(/^﻿/, "");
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

test("a CSV dropped on the page is reviewed like an upload", async ({ page }) => {
  await openDemo(page);

  const dataTransfer = await page.evaluateHandle(() => {
    const transfer = new DataTransfer();
    transfer.items.add(new File(["Item Code,Cases,Pack Size\nSKU-9,2,5\n"], "dropped.csv", { type: "text/csv" }));
    return transfer;
  });
  await page.dispatchEvent("main", "dragenter", { dataTransfer });
  await expect(page.locator(".drop-overlay")).toBeVisible();
  await page.dispatchEvent("main", "drop", { dataTransfer });
  await expect(page.locator(".drop-overlay")).toHaveCount(0);

  await expect(page.locator("#source-meta")).toContainText("dropped.csv");
  await expectTotals(page, 1, 0, 10);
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

/** Builds a DataTransfer holding files made in the page: [name, content, type]. */
async function filesToDrop(page, files) {
  return page.evaluateHandle((list) => {
    const transfer = new DataTransfer();
    for (const [name, content, type] of list) transfer.items.add(new File([content], name, { type }));
    return transfer;
  }, files);
}

test("workbooks and binary files are refused with a hint, and the review stays", async ({ page }, testInfo) => {
  await openDemo(page);

  // An .xlsx renamed to .csv is caught by its first bytes.
  const disguised = testInfo.outputPath("stock.csv");
  await writeFile(disguised, Buffer.from([0x50, 0x4b, 0x03, 0x04, 0x14, 0x00, 0x06, 0x00]));
  await page.locator("#csv-file").setInputFiles(disguised);
  await expect(page.locator("#source-error")).toContainText("stock.csv is a spreadsheet workbook, not a CSV");
  await expect(page.locator("#source-error")).toContainText("CSV UTF-8");
  await expectDemoReview(page);

  const workbook = await filesToDrop(page, [["stock.xlsx", "PK", ""]]);
  await page.dispatchEvent("main", "drop", { dataTransfer: workbook });
  await expect(page.locator("#source-error")).toContainText("stock.xlsx is a spreadsheet workbook");

  const picture = await filesToDrop(page, [["photo.png", "not a sheet", "image/png"]]);
  await page.dispatchEvent("main", "drop", { dataTransfer: picture });
  await expect(page.locator("#source-error")).toContainText("photo.png is not a CSV or a recipe");

  const two = await filesToDrop(page, [
    ["a.csv", "Item Code,Cases,Pack Size\nA,1,1\n", "text/csv"],
    ["b.csv", "Item Code,Cases,Pack Size\nB,1,1\n", "text/csv"],
  ]);
  await page.dispatchEvent("main", "drop", { dataTransfer: two });
  await expect(page.locator("#source-error")).toContainText("Drop one file at a time: 2 files were dropped");
  await expectDemoReview(page);
});

test("a CSV saved in Windows-1252 is read with a notice", async ({ page }, testInfo) => {
  await openDemo(page);

  const path = testInfo.outputPath("latin1.csv");
  await writeFile(path, Buffer.from("Item Code,Cases,Pack Size\nCAFÉ-1,2,3\n", "latin1"));
  await page.locator("#csv-file").setInputFiles(path);

  await expect(page.locator("#source-meta")).toContainText("Windows-1252");
  await expect(page.locator("#source-encoding")).toContainText("not UTF-8");
  await expect(page.locator("p.status")).toHaveText("Loaded latin1.csv: 1 row. Check the column bindings.");
  await expectTotals(page, 1, 0, 6);
  await expect(page.locator('[data-row="2"] [data-field="sku"] [data-kind="original"]')).toContainText("CAFÉ-1");

  await shot(page, testInfo, "09-windows-1252.png");
});

test("a semicolon-separated file is reviewed like a comma-separated one", async ({ page }, testInfo) => {
  await openDemo(page);

  const path = testInfo.outputPath("semicolons.csv");
  await writeFile(path, "Item Code;Cases;Pack Size\nSKU-1;2;6\nSKU-2;1;4\n");
  await page.locator("#csv-file").setInputFiles(path);

  await expect(page.locator("#source-meta")).toContainText("semicolon-separated");
  await expectTotals(page, 2, 0, 16);
});

test("picking a column another field uses swaps the two", async ({ page }) => {
  await openDemo(page);

  await page.locator("#bind-cases").selectOption("Pack Size");
  await expect(page.locator("#bind-cases")).toHaveValue("Pack Size");
  await expect(page.locator("#bind-units_per_case")).toHaveValue("Cases");
  await expect(page.locator("#binding-error")).toHaveCount(0);
  // Multiplying the other way round gives the same units; row 7's blank cell is now its case count.
  await expectTotals(page, 3, 3, 32);
  await expect(page.locator('[data-row="7"] [data-reason]')).toHaveText(["cases must be a whole number of 0 or more"]);
});

test("a header name that heads two columns cannot be bound", async ({ page }, testInfo) => {
  await openDemo(page);

  const path = testInfo.outputPath("repeated.csv");
  await writeFile(path, "Item Code,Qty,Pack Size,Qty\nSKU-1,2,6,1\n");
  await page.locator("#csv-file").setInputFiles(path);

  await expect(page.locator("#binding-repeated")).toContainText("“Qty” heads more than one column");
  await expect(page.locator("#bind-sku option:disabled", { hasText: "name repeated" })).toHaveCount(2);
  // Only two columns can be bound, so the third binding falls on Qty and the server explains why it fails.
  await expect(page.locator("#binding-error")).toContainText("heads more than one column (columns 2 and 4)");
  await expect(page.locator("p.status")).toHaveText(
    "Loaded repeated.csv: 1 row. The column bindings need a fix before review.",
  );

  await shot(page, testInfo, "10-repeated-header.png");
});

test("a plan that does not compile leaves the instruction bar alone (model endpoint mocked)", async ({ page }) => {
  await page.route("**/api/capabilities", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), ai: true } });
  });
  let calls = 0;
  await page.route("**/api/instructions/ai", async (route) => {
    calls += 1;
    if (calls === 1) {
      await route.fulfill({
        status: 429,
        headers: { "Retry-After": "5" },
        json: {
          error: {
            code: "ai_busy",
            message: "Other AI plans are being made on this server right now. Try again in a few seconds.",
          },
        },
      });
      return;
    }
    await route.fulfill({
      json: {
        preview: {
          instructions: ["show rejected rows first", "multiply cases by units per case"],
          steps: [
            { op: "order", rejected: "first" },
            { op: "multiply", left: "cases", right: "units_per_case", into: "units" },
          ],
        },
      },
    });
  });

  await openDemo(page);
  await page.locator("#instructions").fill("reject duplicate SKUs");
  await page.locator("#ai-instruction").fill("rejected first, then work out the units");

  await page.locator("#ai-preview").click();
  await expect(page.locator("#ai-error")).toContainText("Try again in a few seconds");

  await page.locator("#ai-preview").click();
  await expect(page.locator("#ai-plan")).toContainText("show rejected rows first");

  // While the plan is being applied it can be neither applied again nor discarded.
  let releaseApply = () => {};
  const applying = new Promise((resolve) => (releaseApply = resolve));
  await page.route("**/api/instructions", async (route) => {
    await applying;
    await route.continue();
  });
  await page.locator("#ai-apply").click();
  await expect(page.locator("#ai-apply")).toHaveText("Applying…");
  await expect(page.locator("#ai-apply")).toBeDisabled();
  await expect(page.locator("#ai-discard")).toBeDisabled();
  releaseApply();

  await expect(page.locator("#ai-error")).toContainText("must be the last instruction");
  await expect(page.locator("#ai-discard")).toBeEnabled();
  await expect(page.locator("#ai-plan")).toBeVisible();
  // The draft the analyst typed is untouched, and the applied recipe is unchanged.
  await expect(page.locator("#instructions")).toHaveValue("reject duplicate SKUs");
  await expect(page.locator("#instruction-error")).toHaveCount(0);
  await expectTotals(page, 3, 3, 32);
});

test("a file dropped while another one loads is refused, and the first one finishes", async ({ page }) => {
  await openDemo(page);

  let releaseCompile = () => {};
  const compiling = new Promise((resolve) => (releaseCompile = resolve));
  await page.route("**/api/instructions", async (route) => {
    await compiling;
    await route.continue();
  });

  const first = await filesToDrop(page, [["first.csv", "Item Code,Cases,Pack Size\nA,1,2\n", "text/csv"]]);
  await page.dispatchEvent("main", "drop", { dataTransfer: first });
  // Controls that would compile against the old headers wait for the file.
  await expect(page.locator("#bind-sku")).toBeDisabled();
  await expect(page.locator("#apply-instructions")).toBeDisabled();

  const second = await filesToDrop(page, [["second.csv", "Item Code,Cases,Pack Size\nB,1,1\n", "text/csv"]]);
  await page.dispatchEvent("main", "drop", { dataTransfer: second });
  await expect(page.locator("#source-error")).toContainText("A file is still loading");
  const recipe = await filesToDrop(page, [["recipe.json", "{}", "application/json"]]);
  await page.dispatchEvent("main", "drop", { dataTransfer: recipe });
  await expect(page.locator("#recipe-error")).toContainText("recipe.json was not applied");

  releaseCompile();
  await expect(page.locator("p.status")).toHaveText("Loaded first.csv: 1 row. Check the column bindings.");
  await expect(page.locator("#source-error")).toHaveCount(0);
  await expect(page.locator("#bind-sku")).toBeEnabled();
  await expectTotals(page, 1, 0, 2);
});
