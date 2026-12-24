import { posthog } from "posthog-js";

import { POSTHOG_KEY } from "./env";

if (POSTHOG_KEY !== "") {
  posthog.init(POSTHOG_KEY, {
    advanced_disable_flags: true,
    api_host: "https://us.i.posthog.com",
    autocapture: false,
    capture_dead_clicks: false,
    capture_exceptions: false,
    capture_heatmaps: false,
    capture_pageleave: false,
    capture_pageview: "history_change",
    capture_performance: false,
    // Stores nothing in the browser. The privacy page relies on this.
    cookieless_mode: "always",
    disable_external_dependency_loading: true,
    disable_session_recording: true,
    disable_surveys: true,
    person_profiles: "never",
  });
}
