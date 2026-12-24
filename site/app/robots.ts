import type { MetadataRoute } from "next";

/** Pages are crawlable. The update feed and the downloads are for machines. */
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
