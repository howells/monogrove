import type { NextConfig } from "next";

import "./env";

const noIndexHeaders = [{ key: "X-Robots-Tag", value: "noindex, nofollow" }];

const config: NextConfig = {
  headers: () => [
    { headers: noIndexHeaders, source: "/appcast.xml" },
    { headers: noIndexHeaders, source: "/releases/:path*" },
  ],
  reactStrictMode: true,
  turbopack: {
    root: process.cwd(),
  },
};

export default config;
