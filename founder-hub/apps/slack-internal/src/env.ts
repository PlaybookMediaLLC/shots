import { createEnv } from "@t3-oss/env-core";
import { z } from "zod";

import { slackEnvSchema } from "@hypr/slack-utils";

export const env = createEnv({
  server: {
    ...slackEnvSchema,
    MODAL_TOKEN_ID: z.string().startsWith("ak-"),
    MODAL_TOKEN_SECRET: z.string().startsWith("as-"),
  },
  runtimeEnv: process.env,
  emptyStringAsUndefined: true,
});
