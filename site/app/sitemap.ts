import type { MetadataRoute } from "next";

/**
 * The homepage, changelog and privacy page. `lastModified` is the build time;
 * switch to each route's git date if they start to change separately.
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
