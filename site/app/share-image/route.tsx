import { readFileSync } from "node:fs";
import path from "node:path";

import { ImageResponse } from "next/og";

const size = { height: 630, width: 1200 };

// Read once at module load rather than on every request.
const dataUri = (file: string) =>
  `data:image/png;base64,${readFileSync(
    path.join(process.cwd(), "public", file)
  ).toString("base64")}`;

const icon = dataUri("icon.png");
const app = dataUri("hero/app-light.png");

/** The headline above the app, which runs off the bottom of the card. */
export const GET = () =>
  new ImageResponse(
    <div
      // oxlint-disable-next-line react-doctor/no-inline-exhaustive-style -- satori (next/og) only supports inline styles; CSS classes/modules are not an option here.
      style={{
        background: "#F9F5EC",
        color: "#0D1317",
        display: "flex",
        flexDirection: "column",
        height: "100%",
        overflow: "hidden",
        padding: "48px 64px 0",
        width: "100%",
      }}
    >
      <div
        style={{
          alignItems: "center",
          display: "flex",
          flexShrink: 0,
          fontSize: 28,
        }}
      >
        {/* oxlint-disable-next-line nextjs/no-img-element -- satori renders plain img elements only */}
        <img alt="" height={48} src={icon} width={48} />
        <span style={{ marginLeft: 14 }}>Monogrove</span>
      </div>
      <div
        style={{
          flexShrink: 0,
          fontSize: 68,
          letterSpacing: "-0.04em",
          lineHeight: 1.02,
          marginTop: 24,
          maxWidth: 960,
        }}
      >
        See what’s out of date in every project on your Mac
      </div>
      {/* oxlint-disable-next-line nextjs/no-img-element -- satori renders plain img elements only */}
      <img
        alt=""
        height={845}
        src={app}
        style={{
          borderRadius: 22,
          boxShadow:
            "0 0 0 1px rgba(13,19,23,0.14), 0 20px 60px rgba(20,40,38,0.2)",
          flexShrink: 0,
          marginTop: 36,
        }}
        width={1072}
      />
    </div>,
    size
  );
