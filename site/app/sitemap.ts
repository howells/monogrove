import type { MetadataRoute } from "next";

/**
 * sitemap.xml — the homepage plus the two content routes. `lastModified`
 * uses build time, which is what Vercel deploys care about; switch to
 * git-based per-route mtime once these routes change independently.
 */
export default function sitemap(): MetadataRoute.Sitemap {
  const lastModified = new Date();

  return [
    {
      changeFrequency: "weekly",
      lastModified,
      priority: 1,
      url: "https://monogrove.com",
    },
    {
      changeFrequency: "weekly",
      lastModified,
      priority: 0.8,
      url: "https://monogrove.com/changelog",
    },
    {
      changeFrequency: "yearly",
      lastModified,
      priority: 0.5,
      url: "https://monogrove.com/privacy",
    },
  ];
}
