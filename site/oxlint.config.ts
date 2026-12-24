import next from "@howells/lint/oxlint/next";
import {
  playwrightJsPlugins,
  playwrightOverride,
} from "@howells/lint/oxlint/playwright";
import { defineConfig } from "oxlint";

export default defineConfig({
  extends: [next],
  jsPlugins: playwrightJsPlugins,
  overrides: [playwrightOverride(["tests/**/*.spec.ts"])],
});
