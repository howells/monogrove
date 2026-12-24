import type { MetadataRoute } from "next";

/**
 * robots.txt — generated at build time. Marketing pages are crawlable;
 * app update feeds and binary downloads are machine-only surfaces.
 */
export default function robots(): MetadataRoute.Robots {
  return {
    rules: {
      allow: "/",
      disallow: ["/appcast.xml", "/releases/"],
      userAgent: "*",
    },
    sitemap: "https://monogrove.com/sitemap.xml",
  };
}
