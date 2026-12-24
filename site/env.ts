/* oxlint-disable no-restricted-properties -- this file is where the environment is read */

/** Set only for monogrove.com, so local builds and forks send no analytics. */
export const POSTHOG_KEY = process.env.NEXT_PUBLIC_POSTHOG_KEY ?? "";

if (process.env.VERCEL_ENV === "production" && POSTHOG_KEY === "") {
  throw new Error("NEXT_PUBLIC_POSTHOG_KEY is not set for monogrove.com");
}
