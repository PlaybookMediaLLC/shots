# `@shots/plugin-sdk`

Typed plugin SDK for extending **Shots Founder Hub Desktop** with custom views,
meeting summary templates, post-capture hooks, and export targets.

## Install

```bash
npm install @shots/plugin-sdk
```

## Example

```ts
import { definePlugin } from "@shots/plugin-sdk";

export default definePlugin({
  id: "acme.release-digest",
  manifest: {
    id: "acme.release-digest",
    name: "Release Digest",
    version: "0.1.0",
    permissions: ["templates:register", "exports:register"],
  },
  onload(ctx) {
    ctx.registerTemplate?.({
      id: "release-readiness",
      title: "Release Readiness Brief",
      sections: [
        { title: "Shipped Changes" },
        { title: "Customer Proof Points" },
        { title: "Launch Channels" },
      ],
    });
  },
});
```
