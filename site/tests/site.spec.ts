import { readFile } from "node:fs/promises";

import { AxeBuilder } from "@axe-core/playwright";
import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";

const INSTALL_COMMAND =
  "brew tap howells/tap && brew trust howells/tap && brew install --cask monogrove";

const HEADLINE = "See what’s out of date in every project on your Mac";

const RELEASE_VERSION = "0.4.7";
const RELEASE_FILENAME = `Monogrove-${RELEASE_VERSION}.dmg`;

const RELEASE_LOCATION = `https://github.com/howells/monogrove-releases/releases/download/v${RELEASE_VERSION}/${RELEASE_FILENAME}`;

const expectNoAxeViolations = async (page: Page) => {
  const results = await new AxeBuilder({ page }).analyze();
  expect(results.violations).toEqual([]);
};

const expectNoHorizontalOverflow = async (page: Page) => {
  const dimensions = await page.evaluate(() => ({
    clientWidth: document.documentElement.clientWidth,
    scrollWidth: document.documentElement.scrollWidth,
  }));

  expect(dimensions.scrollWidth).toBeLessThanOrEqual(dimensions.clientWidth);
};

test.describe("homepage", () => {
  test("is accessible and responsive at a mobile viewport", async ({
    page,
  }) => {
    await page.setViewportSize({ height: 844, width: 390 });
    await page.goto("/");

    await expect(
      page.getByRole("heading", { level: 1, name: HEADLINE })
    ).toBeVisible();
    await expectNoHorizontalOverflow(page);
    await expectNoAxeViolations(page);

    await page.setViewportSize({ height: 844, width: 320 });
    await expectNoHorizontalOverflow(page);
  });

  test("follows the system setting, with the terminal always dark", async ({
    page,
  }) => {
    const brightness = async (selector: string) =>
      await page
        .locator(selector)
        .first()
        .evaluate((element) => {
          const context = document.createElement("canvas").getContext("2d");

          if (!context) {
            throw new Error("canvas is unavailable");
          }

          context.fillStyle = getComputedStyle(element).backgroundColor;
          context.fillRect(0, 0, 1, 1);

          return context.getImageData(0, 0, 1, 1).data[0] ?? 0;
        });

    const appPicture = page.getByRole("img", {
      name: /^Monogrove listing outdated packages/iu,
    });

    await page.emulateMedia({ colorScheme: "light" });
    await page.goto("/");
    expect(await brightness(".d1")).toBeGreaterThan(200);
    expect(await brightness(".night")).toBeLessThan(60);
    await expect(appPicture).toHaveJSProperty("complete", true);
    expect(
      await appPicture.evaluate((image: HTMLImageElement) => image.currentSrc)
    ).toContain("app-light");
    await expectNoAxeViolations(page);

    await page.emulateMedia({ colorScheme: "dark" });
    await page.reload();
    expect(await brightness(".d1")).toBeLessThan(60);
    expect(
      await appPicture.evaluate((image: HTMLImageElement) => image.currentSrc)
    ).toContain("app-dark");
    await expectNoAxeViolations(page);
  });

  test("honours reduced motion without removing regular transitions", async ({
    page,
  }) => {
    const durations = async () =>
      await page
        .locator(".d1-link")
        .evaluateAll((links) =>
          links.map((link) => getComputedStyle(link).transitionDuration)
        );

    await page.goto("/");
    const [regular] = await durations();
    expect(regular).not.toMatch(/^0s(?:, 0s)*$/u);
    await page.emulateMedia({ reducedMotion: "reduce" });

    for (const duration of await durations()) {
      expect(duration).toMatch(/^0s(?:, 0s)*$/u);
    }
  });

  test("announces clipboard success", async ({ page }) => {
    // A deterministic pre-hydration stub avoids browser/CI permission policy
    // differences while exercising the production success path unchanged.
    await page.addInitScript(() => {
      Object.defineProperty(navigator, "clipboard", {
        configurable: true,
        value: {
          writeText: async (text: string) => {
            document.documentElement.dataset.copied = text;
            await Promise.resolve();
          },
        },
      });
    });
    await page.goto("/");

    await page.getByRole("button", { name: "Copy commands" }).click();
    await expect(page.getByRole("status")).toHaveText(
      "Install commands copied to your clipboard."
    );
    await expect(page.locator("html")).toHaveAttribute(
      "data-copied",
      INSTALL_COMMAND
    );
  });

  test("announces clipboard failure with a manual recovery", async ({
    page,
  }) => {
    // The failure is injected before application code so no browser-specific
    // clipboard permission prompt can turn this into a flaky branch test.
    await page.addInitScript(() => {
      Object.defineProperty(navigator, "clipboard", {
        configurable: true,
        value: {
          writeText: async () => {
            await Promise.reject(new Error("clipboard denied"));
          },
        },
      });
    });
    await page.goto("/");

    await page.getByRole("button", { name: "Copy commands" }).click();
    await expect(page.getByRole("status")).toHaveText(
      "Couldn't reach the clipboard. Select the commands above and copy them."
    );
  });
});

test.describe("content routes", () => {
  test("renders every appcast release as safe, accessible changelog text", async ({
    page,
  }) => {
    // The feed's header comment contains a literal <item> example, so count
    // only elements after stripping comments exactly as the site parser does.
    const appcast = await readFile(
      new URL("../public/appcast.xml", import.meta.url),
      "utf-8"
    );

    const releaseCount =
      appcast.replaceAll(/<!--[\s\S]*?-->/gu, "").match(/<item\b/gu)?.length ??
      0;

    await page.goto("/changelog");
    await expect(
      page.getByRole("heading", { level: 1, name: "Changelog." })
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 2, name: RELEASE_VERSION })
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: `Download ${RELEASE_VERSION}` })
    ).toHaveAttribute(
      "href",
      `https://monogrove.com/releases/${RELEASE_FILENAME}`
    );
    await expect(
      page.getByRole("heading", { level: 3, name: "What's new" }).first()
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 3, name: "Improvements" }).first()
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 3, name: "Notes" }).first()
    ).toBeVisible();
    await expect(page.locator("ol > li")).toHaveCount(releaseCount);

    const text = await page.locator("main, .d1").first().textContent();
    expect(text).not.toMatch(
      /<\/?(?:strong|code)>|&(?:amp|lt|gt|quot|apos|#\d+|#x[\da-f]+);/iu
    );
    await expectNoAxeViolations(page);
  });

  test("explains each local and network privacy boundary", async ({ page }) => {
    await page.goto("/privacy");
    await expect(
      page.getByRole("heading", { level: 1, name: "Privacy." })
    ).toBeVisible();

    await Promise.all(
      [
        "Package lookups",
        "Security advisories",
        "Release notes",
        "Update checks",
        "Running updates",
        "This website",
        "What this can’t cover",
      ].map(async (name) => {
        await expect(
          page.getByRole("heading", { level: 2, name })
        ).toBeVisible();
      })
    );

    const text = await page.locator(".d1").textContent();
    expect(text).toContain("ordinary metadata of an HTTPS request");
    expect(text).toContain("aren’t looked up anywhere");
    expect(text).not.toMatch(
      /network requests? (?:are|is) indistinguishable/iu
    );
    expect(text).toContain("counts page visits, download clicks and copies");
    expect(text).toContain("no cookies and stores nothing in your browser");
    await expectNoAxeViolations(page);
  });

  test("publishes route discovery, canonical metadata, and safe release redirects", async ({
    page,
    request,
  }) => {
    const sitemapResponse = await request.get("/sitemap.xml");
    expect(sitemapResponse.ok()).toBe(true);
    const sitemap = await sitemapResponse.text();
    expect(sitemap).toContain("<loc>https://monogrove.com</loc>");
    expect(sitemap).toContain("<loc>https://monogrove.com/changelog</loc>");
    expect(sitemap).toContain("<loc>https://monogrove.com/privacy</loc>");

    const release = await request.get(`/releases/${RELEASE_FILENAME}`, {
      maxRedirects: 0,
    });

    expect(release.status()).toBe(302);
    expect(release.headers().location).toBe(RELEASE_LOCATION);
    const invalidRelease = await request.get("/releases/Monogrove-latest.dmg");
    expect(invalidRelease.status()).toBe(404);

    await page.goto("/changelog");
    await expect(page.locator('link[rel="canonical"]')).toHaveAttribute(
      "href",
      "https://monogrove.com/changelog"
    );
    await page.goto("/privacy");
    await expect(page.locator('link[rel="canonical"]')).toHaveAttribute(
      "href",
      "https://monogrove.com/privacy"
    );
  });
});
