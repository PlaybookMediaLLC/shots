import { PLAN_PRICES, usd } from "@/lib/billing/plans";
import { PRODUCT_FACTS, atLeast } from "@/lib/seo/product-facts";

const STUDIO_PRICE = `From ${usd(PLAN_PRICES.pro)}/mo`;

/** The date every competitor pricing and feature claim on /compare/* was last verified. */
export const CLAIMS_CHECKED = "2026-12-03";

export const CLAIMS_CHECKED_LABEL = new Date(CLAIMS_CHECKED).toLocaleDateString(
  "en-US",
  { year: "numeric", month: "long", day: "numeric" },
);

export interface ComparisonData {
  slug: string;
  competitorName: string;
  competitorUrl: string;
  tagline: string;
  metaTitle: string;
  metaDescription: string;
  keywords: string[];
  competitorPricing: string;
  competitorLimitations: string[];
  studioAdvantages: string[];
  features: {
    name: string;
    studio: string;
    competitor: string;
  }[];
  verdict: string;
  faqs: { q: string; a: string }[];
  /**
   * Set where the competitor does a job this product does not, so the page says
   * so up front instead of implying a like-for-like swap.
   */
  scopeNote?: string;
  /**
   * Where the page's calls to action point. Defaults to the editor; a
   * comparison against a single-purpose tool links to our matching tool.
   */
  cta?: { href: string; label: string };
}

export const comparisons: ComparisonData[] = [
  {
    slug: "pika-style",
    competitorName: "Pika Style",
    competitorUrl: "https://pika.style",
    tagline:
      "Shots includes 3D tilt, animations, and video export in every plan, where Pika Style puts tilt and background images on its Pro plan.",
    metaTitle: "Shots vs Pika Style: Pika Style Alternative",
    metaDescription:
      `Compare Shots vs Pika Style. Both beautify screenshots; Shots includes 3D tilt, animations, video export, and ${atLeast(PRODUCT_FACTS.backgrounds)} backgrounds in every plan, with no watermark.`,
    keywords: [
      "pika style alternative",
      "pika style vs shots",
      "shots vs pika",
      "pika style free alternative",
      "pika screenshot editor alternative",
      "better than pika style",
      "pika style competitor",
    ],
    competitorPricing: "Free plan; Pro $13/mo or $150/yr; Lifetime $299",
    competitorLimitations: [
      "Tilt is a Pro feature",
      "Background images are Pro-only",
      "Some mockup templates need a paid plan",
      "Animation and video export not listed",
    ],
    studioAdvantages: [
      `${atLeast(PRODUCT_FACTS.backgrounds)} backgrounds in every plan`,
      `Full animation timeline with ${atLeast(PRODUCT_FACTS.animationPresets)} presets`,
      "3D perspective transforms in every plan",
      "Video export (MP4, WebM, GIF)",
      "No watermarks ever",
      "Open source",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "Free plan, Pro $13/mo" },
      { name: "Backgrounds", studio: `${atLeast(PRODUCT_FACTS.backgrounds)} gradients, solids, images`, competitor: "Gradients free, images on Pro" },
      { name: "Device Frames", studio: "iPhone, MacBook, Apple Watch, Safari, Chrome, Arc", competitor: "iPhone, iPad, Pixel, MacBook, browser" },
      { name: "3D Effects", studio: "Full perspective transforms", competitor: "Tilt on Pro" },
      { name: "Animations", studio: `${atLeast(PRODUCT_FACTS.animationPresets)} presets, keyframe editor`, competitor: "Not listed" },
      { name: "Video Export", studio: "MP4, WebM, GIF", competitor: "Not listed" },
      { name: "Export Resolution", studio: "Up to 5x scale", competitor: "Up to 4K on Pro" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Pika Style has a larger template library and more device models, including iPad and Pixel. Shots is the stronger choice if you want 3D tilt, animation, and video export in one open-source editor, alongside launch features, while Pika Style puts tilt and background images on its $13/mo Pro plan.",
    faqs: [
      {
        q: "Is Shots a good Pika Style alternative?",
        a: `Yes. Shots covers Pika Style's core features (backgrounds, shadows, device and browser frames) and includes 3D tilt, an animation timeline with ${atLeast(PRODUCT_FACTS.animationPresets)} presets, and video export in MP4, WebM, or GIF in every plan. Pika Style offers more templates and device models, with tilt and background images on its Pro plan.`,
      },
      {
        q: "Does Pika Style offer animation or video export?",
        a: `Pika Style's site does not list animation or video export. Shots includes a keyframe animation timeline with ${atLeast(PRODUCT_FACTS.animationPresets)} motion presets and exports MP4, WebM, and GIF.`,
      },
      {
        q: "Which tool has more backgrounds?",
        a: `Shots includes ${atLeast(PRODUCT_FACTS.backgrounds)} gradient, solid, mesh, and image backgrounds in every plan. Pika Style includes gradients on its free plan and puts background images on Pro.`,
      },
    ],
  },
  {
    slug: "shots-so",
    competitorName: "Shots.so",
    competitorUrl: "https://shots.so",
    tagline:
      "Shots.so is a separate product from Shots: a closed-source mockup and animation tool with Free, Basic, and Pro plans. Shots, an open-source launch platform, includes every editor feature in every plan.",
    metaTitle: "Shots vs Shots.so: Shots.so Alternative",
    metaDescription:
      `Compare Shots vs Shots.so, two separate products. Both make device mockups, 3D shots, and animations; Shots includes every editor feature in every plan, is open source, and adds a code image editor and ${atLeast(PRODUCT_FACTS.backgrounds)} backgrounds.`,
    keywords: [
      "shots.so alternative",
      "shots so alternative free",
      "shots vs shots so",
      "shots.so vs shots",
      "better than shots.so",
      "shots.so free alternative",
      "shots so competitor",
    ],
    competitorPricing: "Free, Basic, and Pro plans",
    competitorLimitations: [
      "Some features and assets reserved for Basic and Pro plans",
      "Closed source",
      "No dedicated code to image editor",
    ],
    studioAdvantages: [
      "Every editor feature in every plan",
      "No watermark on any plan",
      "Open source (Apache 2.0)",
      `Animation timeline with ${atLeast(PRODUCT_FACTS.animationPresets)} presets and keyframes`,
      "Video export in MP4, WebM, GIF",
      "Built-in code to image editor",
      "Blur tool for redacting sensitive details",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "Free, Basic, and Pro plans" },
      { name: "Device Frames", studio: "iPhone, MacBook, Apple Watch, Safari, Chrome, Arc", competitor: "iPhone, Android, iPad, desktop, and more" },
      { name: "3D Effects", studio: "Perspective tilt & rotation", competitor: "3D shapes and shadow overlays" },
      { name: "Animations", studio: `${atLeast(PRODUCT_FACTS.animationPresets)} presets, keyframes`, competitor: "Animation presets" },
      { name: "Video Export", studio: "MP4, WebM, GIF", competitor: "Animated video export" },
      { name: "Code Snippets", studio: "Code to image editor", competitor: "Not available" },
      { name: "Export Resolution", studio: "Up to 5x scale", competitor: "Varies by plan" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Shots.so has a wider range of device models, including Android and iPad. Shots covers the same core jobs in every plan, with open source code, and adds a code image editor and a blur tool for redaction.",
    faqs: [
      {
        q: "Is Shots better than Shots.so?",
        a: `It depends on what you need. Shots.so has more device models, including Android phones and iPads. Shots includes every editor feature in every plan: iPhone, MacBook, and Apple Watch mockups, 3D perspective, an animation timeline with ${atLeast(PRODUCT_FACTS.animationPresets)} presets, video export in MP4, WebM, or GIF, a code to image editor, and blur for redacting. It is also open source.`,
      },
      {
        q: "Does Shots.so have animation features?",
        a: `Yes. Shots.so has animation presets for short product videos. Shots also animates screenshots, with a keyframe timeline and ${atLeast(PRODUCT_FACTS.animationPresets)} presets, and exports MP4, WebM, or GIF.`,
      },
      {
        q: "Can I switch from Shots.so to Shots?",
        a: "Yes. Open the Shots editor and drop in your screenshot. There is nothing to install, and every editor feature is included in every plan.",
      },
    ],
  },
  {
    slug: "snagit",
    scopeNote:
      "Snagit captures your screen and records it. Shots does not: it starts from an image you already have. Take the shot with your operating system shortcut (Cmd+Shift+4 on macOS, Win+Shift+S on Windows) or with Snagit itself, then bring the file here for backgrounds, mockups, 3D, and animation. If screen capture and recording are what you need, Snagit is the right tool.",
    competitorName: "Snagit",
    competitorUrl: "https://www.techsmith.com/snagit",
    tagline:
      "A browser-based alternative to Snagit for screenshot beautification and sharing.",
    metaTitle: "Shots vs Snagit: In-Browser Alternative",
    metaDescription:
      "Compare Shots vs Snagit. Shots runs in your browser with gradient backgrounds, 3D effects, animations, and video export. No download required.",
    keywords: [
      "snagit alternative free",
      "snagit alternative",
      "shots vs snagit",
      "free snagit alternative",
      "snagit free alternative online",
      "browser based snagit alternative",
      "snagit competitor free",
    ],
    competitorPricing: "One-time purchase ~$63",
    competitorLimitations: [
      "Requires desktop installation",
      "Paid software (no free version)",
      "Windows/Mac only",
      "No animation timeline or motion presets",
      "No gradient backgrounds or mockup styling",
      "Heavy application (200MB+)",
    ],
    studioAdvantages: [
      "Runs in any browser",
      "No installation needed",
      `${atLeast(PRODUCT_FACTS.backgrounds)} styled backgrounds`,
      "3D perspective effects",
      `Animation with ${atLeast(PRODUCT_FACTS.animationPresets)} presets`,
      "Video export (MP4, WebM, GIF)",
      "Works on any OS including Chromebook",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "~$63 one-time" },
      { name: "Platform", studio: "Any browser (web app)", competitor: "Windows, Mac desktop" },
      { name: "Installation", studio: "None required", competitor: "Desktop app download" },
      { name: "Screen Capture", studio: "Via browser or OS tools", competitor: "Built-in capture" },
      { name: "Backgrounds", studio: `${atLeast(PRODUCT_FACTS.backgrounds)} gradients, solids`, competitor: "Solid colors only" },
      { name: "Device Frames", studio: "iPhone, MacBook, Apple Watch, Safari, Chrome, Arc", competitor: "Not available" },
      { name: "3D Effects", studio: "Perspective transforms", competitor: "Not available" },
      { name: "Animations", studio: `${atLeast(PRODUCT_FACTS.animationPresets)} presets, keyframes`, competitor: "Basic GIF recording" },
      { name: "Video Export", studio: "MP4, WebM, GIF from timeline", competitor: "Screen recording only" },
      { name: "Annotations", studio: "Text, arrows, overlays", competitor: "Text, arrows, shapes" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Snagit excels at screen capture and annotation for enterprise teams. Shots is the better pick for beautifying screenshots with backgrounds, 3D effects, and animations, and it adds launch features on top of the editor.",
    faqs: [
      {
        q: "Can Shots replace Snagit?",
        a: "For screenshot beautification, yes. Shots offers gradient backgrounds, 3D effects, device frames, and animation that Snagit does not. Snagit has built-in screen capture and enterprise features like scrolling capture, which Shots handles through browser/OS screenshot tools instead.",
      },
      {
        q: "How does Shots pricing compare to Snagit's?",
        a: `Shots plans start at ${usd(PLAN_PRICES.pro)}/mo and include the editor with no watermark, plus the launch platform. Snagit costs approximately $63 as a one-time purchase plus upgrade fees for major versions, and covers screen capture rather than launch work.`,
      },
      {
        q: "Does Shots work on Chromebooks?",
        a: "Yes. Shots runs in any modern browser, including Chrome on Chromebooks, Linux, and mobile devices. Snagit only runs on Windows and macOS desktops.",
      },
    ],
  },
  {
    slug: "cleanshot-x",
    scopeNote:
      "CleanShot X is a macOS capture app: screen recording, scrolling capture, pinned overlays, and a capture hotkey. Shots does none of that. It picks up after the capture, turning an existing image into a presentable graphic in any browser on any operating system. If you want the capture workflow itself, and you are on a Mac, CleanShot X is the right tool.",
    competitorName: "CleanShot X",
    competitorUrl: "https://cleanshot.com",
    tagline:
      "A cross-platform alternative to CleanShot X that runs in your browser.",
    metaTitle:
      "Shots vs CleanShot X: Cross-Platform Alternative",
    metaDescription:
      "Compare Shots vs CleanShot X. Shots is cross-platform and adds gradient backgrounds, 3D effects, animations, and video export. No macOS required.",
    keywords: [
      "cleanshot x alternative",
      "cleanshot alternative free",
      "cleanshot x free alternative",
      "shots vs cleanshot",
      "cleanshot x vs shots",
      "cleanshot alternative windows",
      "cleanshot competitor",
    ],
    competitorPricing: "$29 one-time or $8/mo (Cloud)",
    competitorLimitations: [
      "macOS only",
      "Paid software",
      "No web-based editor",
      "No animation timeline",
      "Limited background styling",
      "No 3D perspective transforms",
    ],
    studioAdvantages: [
      "Works on any OS",
      "Runs in browser (no install)",
      `${atLeast(PRODUCT_FACTS.backgrounds)} gradient backgrounds`,
      "3D perspective effects",
      "Full animation timeline",
      "Video export (MP4, WebM, GIF)",
      "Open source",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "$29+ one-time" },
      { name: "Platform", studio: "Any browser", competitor: "macOS only" },
      { name: "Screen Capture", studio: "Via browser/OS tools", competitor: "Built-in (excellent)" },
      { name: "Background Styling", studio: `${atLeast(PRODUCT_FACTS.backgrounds)} gradients, images`, competitor: "Basic solid backgrounds" },
      { name: "Device Frames", studio: "iPhone, MacBook, Apple Watch, Safari, Chrome, Arc", competitor: "Not available" },
      { name: "3D Effects", studio: "Full perspective transforms", competitor: "Not available" },
      { name: "Animations", studio: `${atLeast(PRODUCT_FACTS.animationPresets)} presets, keyframes`, competitor: "Not available" },
      { name: "Video Export", studio: "MP4, WebM, GIF", competitor: "Screen recording" },
      { name: "Cloud Storage", studio: "Designs saved to your workspace", competitor: "CleanShot Cloud" },
      { name: "Annotations", studio: "Text, arrows, overlays", competitor: "Text, arrows, shapes, blur" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "CleanShot X is the best macOS screen capture tool. Shots is the better choice for screenshot beautification with backgrounds, 3D effects, and animations, and works on any platform.",
    faqs: [
      {
        q: "Is Shots a good CleanShot X alternative?",
        a: "For screenshot beautification, yes. Shots offers gradient backgrounds, 3D perspective, animations, and video export that CleanShot X lacks. CleanShot X has superior built-in screen capture, scrolling capture, and macOS integration.",
      },
      {
        q: "Can I use Shots on Windows or Linux?",
        a: "Yes. Shots runs in any modern browser on Windows, macOS, Linux, and Chromebooks. CleanShot X is macOS-only.",
      },
      {
        q: "Does CleanShot X have animation features?",
        a: `No. CleanShot X focuses on screen capture and basic annotation. Shots provides a full animation timeline with ${atLeast(PRODUCT_FACTS.animationPresets)} presets and exports animations as MP4, WebM, or GIF.`,
      },
    ],
  },
  {
    slug: "screely",
    competitorName: "Screely",
    competitorUrl: "https://screely.app",
    tagline:
      "More backgrounds, effects, and export options than Screely, with no watermark.",
    metaTitle: "Shots vs Screely: More Features",
    metaDescription:
      `Compare Shots vs Screely. Both are screenshot editors, but Shots adds 3D effects, animations, video export, device frames, and ${atLeast(PRODUCT_FACTS.backgrounds)} backgrounds.`,
    keywords: [
      "screely alternative",
      "screely vs shots",
      "shots vs screely",
      "better than screely",
      "screely alternative with more features",
      "screely competitor",
    ],
    competitorPricing: "Free",
    competitorLimitations: [
      "Limited background options",
      "macOS and Windows window frames only, no device mockups",
      "No 3D effects",
      "No animation timeline (tab recording via Chrome extension only)",
      "No text overlays",
      "Basic shadow options only",
    ],
    studioAdvantages: [
      `${atLeast(PRODUCT_FACTS.backgrounds)} backgrounds (gradients, images, mesh)`,
      "iPhone, MacBook, and Apple Watch mockups plus window frames",
      "3D perspective transforms",
      `Animation timeline with ${atLeast(PRODUCT_FACTS.animationPresets)} presets`,
      "Video export (MP4, WebM, GIF)",
      "Text and image overlay layers",
      "High-res export up to 5x",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "Free" },
      { name: "Backgrounds", studio: `${atLeast(PRODUCT_FACTS.backgrounds)} gradients, solids, images`, competitor: "Solid colors" },
      { name: "Device Frames", studio: "iPhone, MacBook, Apple Watch, Safari, Chrome, Arc", competitor: "macOS and Windows windows" },
      { name: "Shadows", studio: "Blur, spread, offset, color", competitor: "Basic drop shadow" },
      { name: "3D Effects", studio: "Perspective tilt & rotation", competitor: "Not available" },
      { name: "Animations", studio: `${atLeast(PRODUCT_FACTS.animationPresets)} presets, keyframes`, competitor: "Not available" },
      { name: "Video Export", studio: "MP4, WebM, GIF", competitor: "Tab recording (Chrome extension)" },
      { name: "Text Overlays", studio: `${atLeast(PRODUCT_FACTS.fonts)} fonts, shadows`, competitor: "Not available" },
      { name: "Export", studio: "PNG, JPEG, WebP up to 5x", competitor: "High-resolution PNG or PDF" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      `Screely is a simple tool for adding a window frame to screenshots. Shots does what Screely does and adds ${atLeast(PRODUCT_FACTS.backgrounds)} backgrounds, 3D effects, animations, video export, and device frames.`,
    faqs: [
      {
        q: "How does Shots compare to Screely?",
        a: `Shots covers Screely's screenshot styling and adds ${atLeast(PRODUCT_FACTS.backgrounds)} gradient backgrounds, multiple device frames (macOS, Windows, Arc), 3D perspective transforms, animation timeline, video export, text overlays, and high-res export up to 5x.`,
      },
      {
        q: "Is Screely or Shots better for developers?",
        a: "Shots is the better choice for most developer visuals. It offers a code to image editor, 3D perspective mockups for portfolio images, and animated MP4, WebM, or GIF exports. Screely is simpler and its Chrome extension records tab demos, which Shots does not.",
      },
    ],
  },
  {
    slug: "carbon",
    competitorName: "Carbon",
    competitorUrl: "https://carbon.now.sh",
    tagline:
      "Carbon has more syntax themes and SVG export. Shots adds gradient and pattern backgrounds, transparent PNGs, and a full screenshot and mockup editor for everything else.",
    metaTitle: "Shots vs Carbon: Code to Image",
    metaDescription:
      "Compare Shots vs Carbon for code screenshots. Carbon has more themes and SVG export; Shots adds gradient backgrounds, then browser mockups, 3D effects, and video in its main editor. No watermark.",
    keywords: [
      "carbon alternative",
      "carbon.now.sh alternative",
      "carbon code screenshot alternative",
      "code to image tool",
      "code snippet screenshot generator",
      "shots vs carbon",
      "beautiful code screenshots",
    ],
    competitorPricing: "Free",
    competitorLimitations: [
      "Code only, no screenshot or mockup editing",
      "No gradient background presets",
      "No 3D perspective or animations",
      "PNG and SVG export only",
      "No browser or device frames",
    ],
    studioAdvantages: [
      "Gradient, image, and pattern backgrounds, or a transparent PNG",
      "Code images plus screenshot and mockup editing in one tool",
      "Shareable links that reopen your exact design",
      "Open the PNG in the main editor for browser frames, 3D, and animation",
      "Video export (MP4, WebM, GIF) from the main editor",
      "No watermarks",
      "Open source",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "Free" },
      { name: "Syntax Themes", studio: `${PRODUCT_FACTS.codeThemes}`, competitor: "29" },
      { name: "Backgrounds", studio: "Theme gradients, gradient presets, images, patterns", competitor: "Any color or your own image" },
      { name: "Screenshot Editing", studio: "Full editor", competitor: "Not available" },
      { name: "Device Frames", studio: "macOS title bar; Safari, Chrome, Arc in the main editor", competitor: "macOS-style window only" },
      { name: "3D Effects", studio: "In the main editor", competitor: "Not available" },
      { name: "Animations", studio: `${atLeast(PRODUCT_FACTS.animationPresets)} presets in the main editor`, competitor: "Not available" },
      { name: "Video Export", studio: "MP4, WebM, GIF from the main editor", competitor: "Not available" },
      { name: "Image Export", studio: "PNG at 2x or 4x", competitor: "PNG, SVG" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "Yes (MIT)" },
    ],
    verdict:
      "Carbon is the more established single-purpose code image tool, with more themes (29) and SVG export. Pick Shots if you want gradient or image backgrounds and a main editor that frames, tilts, and animates the result.",
    faqs: [
      {
        q: "Is Shots a good Carbon alternative?",
        a: `Yes, for most uses. Shots makes code images with ${PRODUCT_FACTS.codeThemes} syntax themes, line numbers, a macOS title bar, gradient and image backgrounds, and transparent export. Carbon has more themes (29) and SVG export. Shots' main editor adds browser mockups, 3D transforms, animations, and video export. Carbon is free; Shots plans start at ${usd(PLAN_PRICES.pro)}/mo and include launch features.`,
      },
      {
        q: "Can I export code images as video?",
        a: "Yes. Export the code image as a PNG, open it in the Shots editor, add an animation preset, and export MP4, WebM, or GIF. Carbon exports static PNG and SVG only.",
      },
    ],
  },
  {
    slug: "ray-so",
    competitorName: "Ray.so",
    competitorUrl: "https://ray.so",
    tagline:
      "Ray.so has more themes. Shots adds image and pattern backgrounds plus a full screenshot and mockup editor for frames, 3D, and video.",
    metaTitle: "Shots vs Ray.so: Code Images",
    metaDescription:
      "Compare Shots vs Ray.so for code screenshots. Ray.so has more themes; Shots adds image and pattern backgrounds, then browser mockups, 3D effects, animations, and video in its main editor. No watermark.",
    keywords: [
      "ray.so alternative",
      "ray so alternative",
      "ray.so vs shots",
      "code screenshot tool",
      "code to image generator",
      "raycast code image alternative",
      "code snippet to image",
    ],
    competitorPricing: "Free",
    competitorLimitations: [
      "Code only, no screenshot editing",
      "Fixed set of gradient themes",
      "No browser or device frames",
      "No 3D effects or animations",
      "Static image export only",
    ],
    studioAdvantages: [
      "Gradient, image, and pattern backgrounds",
      "Screenshot and mockup editor in the same tool",
      "Browser frames and device mockups in the main editor",
      "3D perspective transforms and animations in the main editor",
      "Video export (MP4, WebM, GIF)",
      "No watermarks",
      "Open source",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "Free" },
      { name: "Syntax Themes", studio: `${PRODUCT_FACTS.codeThemes}`, competitor: "About 20" },
      { name: "Backgrounds", studio: "Theme gradients, gradient presets, images, patterns", competitor: "Theme gradients" },
      { name: "Screenshot Editing", studio: "Full editor", competitor: "Not available" },
      { name: "Device Frames", studio: "macOS title bar; Safari, Chrome, Arc in the main editor", competitor: "Not available" },
      { name: "3D Effects", studio: "In the main editor", competitor: "Not available" },
      { name: "Animations", studio: `${atLeast(PRODUCT_FACTS.animationPresets)} presets in the main editor`, competitor: "Not available" },
      { name: "Video Export", studio: "MP4, WebM, GIF from the main editor", competitor: "Not available" },
      { name: "Image Export", studio: "PNG at 2x or 4x", competitor: "PNG, SVG" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "Yes (MIT)" },
    ],
    verdict:
      "Ray.so is fast and pretty for a quick code snippet and has more themes. Shots covers the same job and, through its main editor, adds frames, 3D effects, animations, and video export.",
    faqs: [
      {
        q: "Is Shots a good Ray.so alternative?",
        a: `Yes. Shots produces clean code images with ${PRODUCT_FACTS.codeThemes} themes, gradient, image, and pattern backgrounds, and transparent export, and its main editor adds browser mockups, 3D perspective, animations, and video export. It is open source and included in every Shots plan.`,
      },
      {
        q: "Does Ray.so support browser mockups or animations?",
        a: "No. Ray.so exports static code images only. With Shots you can open the code PNG in the main editor, put it in a Safari, Chrome, or macOS frame, tilt it in 3D, animate it, and export as MP4, WebM, or GIF.",
      },
    ],
  },
  {
    slug: "xnapper",
    scopeNote:
      "Xnapper captures the screen and cleans the result up, including automatic text redaction. Shots starts from an image you already have: it has no capture step and no automatic redaction, only a manual blur tool. Use your operating system capture shortcut first, then bring the file here for backgrounds, mockups, 3D, and animation.",
    competitorName: "Xnapper",
    competitorUrl: "https://xnapper.com",
    tagline:
      "Shots gives you Xnapper-style beautified screenshots in the browser, on any OS, with 3D effects, animations, and video export.",
    metaTitle: "Shots vs Xnapper: Online Alternative",
    metaDescription:
      `Compare Shots vs Xnapper. Xnapper is a macOS app; Shots runs in any browser with ${atLeast(PRODUCT_FACTS.backgrounds)} backgrounds, browser mockups, 3D effects, animations, and video export.`,
    keywords: [
      "xnapper alternative",
      "xnapper free alternative",
      "xnapper for windows",
      "xnapper vs shots",
      "screenshot beautifier app alternative",
      "xnapper online alternative",
      "beautiful screenshots mac windows",
    ],
    competitorPricing: "One-time purchase from $29.99, macOS only",
    competitorLimitations: [
      "macOS only, requires install",
      "Paid license required",
      "No 3D perspective effects",
      "No animations or video export",
      "Limited device frame options",
    ],
    studioAdvantages: [
      "Runs in any browser on macOS, Windows, and Linux",
      `${atLeast(PRODUCT_FACTS.backgrounds)} backgrounds and browser mockups`,
      "3D perspective transforms",
      "Animation timeline and video export",
      "No watermarks",
      "Open source",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "$29.99+ one-time" },
      { name: "Platform", studio: "Any browser", competitor: "macOS app" },
      { name: "Backgrounds", studio: `${atLeast(PRODUCT_FACTS.backgrounds)} gradients, solids, images`, competitor: "Gradients and wallpapers" },
      { name: "Device Frames", studio: "Safari, Chrome, Arc, Polaroid, macOS window", competitor: "macOS window" },
      { name: "Screen Capture", studio: "Upload or paste", competitor: "Built-in capture" },
      { name: "3D Effects", studio: "Full perspective transforms", competitor: "Not available" },
      { name: "Animations", studio: `${atLeast(PRODUCT_FACTS.animationPresets)} presets, keyframe editor`, competitor: "Not available" },
      { name: "Video Export", studio: "MP4, WebM, GIF", competitor: "Not available" },
      { name: "Export Resolution", studio: "Up to 5x scale", competitor: "Retina" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Xnapper is a good native macOS capture tool. Shots delivers the same beautified result in the browser, on any OS, and adds 3D, animation, and video export.",
    faqs: [
      {
        q: "Is there a browser-based alternative to Xnapper?",
        a: "Yes. Shots is an open-source alternative to Xnapper that runs in your browser. It adds backgrounds, shadows, browser mockups, 3D effects, and animations to any screenshot, with no watermark, and the editor is included in every Shots plan.",
      },
      {
        q: "Does Xnapper work on Windows?",
        a: "No. Xnapper is macOS only. Shots works in any modern browser on Windows, macOS, Linux, and ChromeOS, so you get the same beautified screenshots without installing anything.",
      },
    ],
  },
  {
    slug: "remove-bg",
    competitorName: "remove.bg",
    competitorUrl: "https://www.remove.bg",
    tagline:
      "Shots removes backgrounds on your own device and gives you the full-resolution PNG, with no upload and no credits.",
    metaTitle: "Shots vs remove.bg: No Upload",
    metaDescription:
      "Shots vs remove.bg: remove backgrounds on your device and download full-resolution transparent PNGs. No upload and no credits.",
    keywords: [
      "remove.bg alternative",
      "remove bg alternative free",
      "remove.bg free alternative",
      "shots vs remove.bg",
      "remove.bg alternative no upload",
      "remove.bg full resolution free",
      "remove.bg moving to canva alternative",
      "private background remover",
    ],
    competitorPricing: "Free previews up to 0.25 MP; 1 credit per high-resolution image",
    competitorLimitations: [
      "Free downloads are previews of up to 0.25 megapixels",
      "Each high-resolution download uses a paid credit",
      "Images are processed on remote servers",
      "Standalone site is being migrated into Canva",
    ],
    studioAdvantages: [
      "Full-resolution transparent PNG, no credits",
      "Runs on your device, the image is never uploaded",
      "Works offline once the model is cached",
      "No credits or watermark",
      "Crisp and soft edge styles with a comparison slider",
      "Open source",
    ],
    features: [
      { name: "Price", studio: STUDIO_PRICE, competitor: "Free previews, credits for HD" },
      { name: "Output Resolution", studio: "Original resolution", competitor: "Up to 0.25 MP preview (free)" },
      { name: "Maximum Resolution", studio: "Original image, up to 50 MB file", competitor: "Up to 50 MP with credits" },
      { name: "Where Processing Happens", studio: "On your device", competitor: "remove.bg servers" },
      { name: "Image Upload", studio: "Never", competitor: "Required" },
      { name: "Works Offline", studio: "Yes, after first load", competitor: "Not available" },
      { name: "API and Apps", studio: "Not available", competitor: "Yes, credit based" },
      { name: "Screenshot and Mockup Editor", studio: "Included", competitor: "Not available" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "remove.bg is a mature service with apps, an API, and server-side models that handle difficult hair detail well, but free downloads are low-resolution previews. Shots is the better fit when you want full-resolution cutouts without per-image credits, or when a photo should never leave your device.",
    faqs: [
      {
        q: "Is Shots a good remove.bg alternative?",
        a: "Yes, for everyday cutouts. Shots removes backgrounds with an AI model that runs in your browser and returns a transparent PNG at the original resolution, with no credits. remove.bg's free downloads are previews of up to 0.25 megapixels, and high-resolution downloads use credits.",
      },
      {
        q: "Does Shots upload my image?",
        a: "No. The image is processed on your device. The only network request is a one-time download of the model weights from Hugging Face, which contains no image data. remove.bg processes images on its own servers.",
      },
      {
        q: "When should I still use remove.bg?",
        a: "When you need an API or its apps, or the best possible detail on hard cases like fine hair against a busy background. Its server-side models are not limited by what a browser can run.",
      },
    ],
    cta: { href: "/remove-background", label: "Remove a Background" },
  },
  {
    slug: "typefully",
    competitorName: "Typefully",
    competitorUrl: "https://typefully.com",
    tagline:
      "Typefully focuses on text-first writing for X, LinkedIn, Threads, and Bluesky. Shots combines a distraction-free composer, Voice DNA, built-in visual studios, 13 channels, MCP/CLI, and owned email broadcasts.",
    metaTitle: "Shots vs Typefully: Typefully Alternative for Builders",
    metaDescription:
      "Compare Shots vs Typefully for developer and founder marketing: multi-platform publishing, Voice DNA, built-in screenshot & code studios, weekly proof digests from git, MCP/CLI, and attribution.",
    keywords: [
      "typefully alternative",
      "typefully vs shots",
      "shots vs typefully",
      "typefully alternative for developers",
      "social scheduler with screenshot editor",
      "typefully free alternative",
    ],
    competitorPricing: "Free tier (limited); Starter, Creator, Team, and Agency paid tiers",
    competitorLimitations: [
      "No built-in screenshot, code snippet, or motion video studio",
      "No GitHub release intake or weekly proof-of-work draft digests",
      "Supports X, LinkedIn, Threads, Bluesky, and Mastodon — lacks YouTube, TikTok, Instagram, Dev.to, Hashnode",
      "No built-in newsletter / owned email broadcast composer",
    ],
    studioAdvantages: [
      "Free Starter sandbox with real publishing (1 social set, 10 posts/mo) plus all visual studios",
      "Built-in Screenshot, Code, Video, and Carousel studios wired directly into the composer",
      "GitHub releases, CLI (`shots share --from-diff`), VS Code, and 45+ MCP tools",
      "13 social & developer channels including Dev.to, Hashnode, YouTube, TikTok, Instagram, Pinterest",
      "Pre-flight Anti-Slop Coach, Voice DNA extraction, auto-UTM /r/ short links, and owned email broadcasts",
      "Open source (Apache 2.0)",
    ],
    features: [
      { name: "Price", studio: `Free sandbox; ${STUDIO_PRICE}`, competitor: "Free tier; paid tiers from ~$12.50/mo+" },
      { name: "Thread & Multi-Channel Composer", studio: "13 channels (X, LinkedIn, Bluesky, Threads, Mastodon, IG, TikTok, YouTube, Dev.to, Hashnode, etc.)", competitor: "X, LinkedIn, Threads, Bluesky, Mastodon" },
      { name: "Visual & Code Studios", studio: "Screenshot, Code, Carousel, Video, Motion built in", competitor: "Media upload only" },
      { name: "GitHub / Release Proof Digests", studio: "Automated weekly proof-of-work drafts from releases & PRs", competitor: "Not available" },
      { name: "MCP, CLI & IDE Workflows", studio: "Official MCP server, `shots` CLI, VS Code extension", competitor: "API & Zapier" },
      { name: "X Links & Auto-Plug", studio: "1-click Move Link to Reply + reusable Auto-Plug presets", competitor: "Auto-Plug & Auto-RT" },
      { name: "Owned Email Broadcasts", studio: "Built-in Creator Hub subscribe + email broadcasts", competitor: "Not available" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Typefully has a beloved writing experience and mature X/LinkedIn creator polish. Choose Shots if you ship software and want your screenshots, code snippets, GitHub releases, 13 channels (including Dev.to & Hashnode), MCP/CLI workflows, and attribution in one open-source platform.",
    faqs: [
      {
        q: "How does Shots compare to Typefully for technical founders?",
        a: "Typefully is great for text-only threads. Shots adds built-in Screenshot, Code, and Video studios, automated Weekly Proof Digests from your shipped releases, a CLI and MCP server for coding agents, and Dev.to/Hashnode cross-posting so builders never start from a blank page.",
      },
      {
        q: "Does Shots have Auto-Plug and Auto-RT like Typefully?",
        a: "Yes. Shots includes Auto-Plug with reusable CTA presets, Auto-RT scheduling, 1-click Move Link to Reply for X reach, and First-Comment automation on LinkedIn, Instagram, and Threads.",
      },
      {
        q: "Can I try Shots free before upgrading?",
        a: "Yes. The Starter Free sandbox includes 1 social set, 10 scheduled posts per month, unlimited drafts, and every visual studio without a credit card.",
      },
    ],
    cta: { href: "/publish", label: "Try Shots Publish Free" },
  },
  {
    slug: "postwise",
    competitorName: "Postwise",
    competitorUrl: "https://postwise.ai",
    tagline:
      "Postwise focuses on AI-generated social ghostwriting for X and LinkedIn. Shots grounds every post in real shipped proof, Voice DNA, and anti-slop guardrails — at a fraction of the price.",
    metaTitle: "Shots vs Postwise: Grounded AI Social Marketing Alternative",
    metaDescription:
      "Compare Shots vs Postwise. Avoid generic AI slop with Shots' Voice DNA, Pre-Flight Anti-Slop Coach, GitHub proof digests, built-in visual studios, and transparent pricing.",
    keywords: [
      "postwise alternative",
      "postwise vs shots",
      "shots vs postwise",
      "ai social media writer without slop",
      "postwise pricing alternative",
    ],
    competitorPricing: "Paid plans starting around $37/mo (Basic) and $59/mo+ (Unlimited)",
    competitorLimitations: [
      "Higher starting price (~$37/mo+) with no free sandbox tier",
      "Primarily focused on X and LinkedIn text generation",
      "No built-in screenshot, code, or video studio",
      "No GitHub release intake, MCP server, or developer blog channels",
    ],
    studioAdvantages: [
      "Free Starter sandbox + Pro plan starting well below Postwise Basic",
      "Proof-first drafting from real releases, diffs, and screenshots — never fabricated claims",
      "Pre-flight Anti-Slop Coach + measurable Voice DNA + editable Voice Memory rules",
      "13 publishing channels + owned email broadcasts + Creator Hub page",
      "Human-in-the-loop review gates; never silently publishes unapproved AI copy",
    ],
    features: [
      { name: "Price", studio: `Free sandbox; ${STUDIO_PRICE}`, competitor: "From ~$37/mo" },
      { name: "Voice Matching", studio: "Measurable Voice DNA + editable Voice Memory + samples", competitor: "GhostWriter AI training" },
      { name: "Anti-Slop Guardrails", studio: "Live deterministic Anti-Slop Coach + brand prohibited phrases", competitor: "Not listed" },
      { name: "Proof Grounding", studio: "GitHub releases, git diffs, screenshots, code cards", competitor: "Prompt-driven text" },
      { name: "Channels", studio: "13 channels including X, LinkedIn, Bluesky, Dev.to, Hashnode, YouTube", competitor: "X and LinkedIn focus" },
      { name: "Visual Studios", studio: "Screenshot, Code, Video, Carousel studios included", competitor: "Not available" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Postwise is built for high-volume AI ghostwriting on X and LinkedIn. Shots is built for technical founders and product teams who refuse generic AI clichés and want grounded, verifiable posts paired with product visuals and measurable attribution.",
    faqs: [
      {
        q: "Why choose Shots over Postwise?",
        a: "Shots starts with a free sandbox and grounds AI drafts in your real releases, screenshots, and measurable Voice DNA rather than generic templates—plus you get 13 channels, visual studios, and attribution links.",
      },
      {
        q: "Does Shots auto-post AI copy without review?",
        a: "No. Weekly Proof Digests, CLI share commands, and MCP draft tools create editable drafts for human review and never auto-approve or silently publish.",
      },
    ],
    cta: { href: "/publish", label: "Start Free in Shots" },
  },
  {
    slug: "buffer",
    competitorName: "Buffer",
    competitorUrl: "https://buffer.com",
    tagline:
      "Buffer charges per connected channel as you scale. Shots offers flat workspace pricing, built-in visual studios, AI Voice DNA, MCP/CLI workflows, and release-to-social automation.",
    metaTitle: "Shots vs Buffer: Flat-Price Buffer Alternative for Product Teams",
    metaDescription:
      "Compare Shots vs Buffer. Skip per-channel pricing penalties and get built-in screenshot/code studios, Voice DNA, GitHub proof digests, MCP/CLI, and tracked attribution.",
    keywords: [
      "buffer alternative",
      "buffer vs shots",
      "shots vs buffer",
      "buffer per channel pricing alternative",
      "developer social media scheduler",
    ],
    competitorPricing: "Free up to 3 channels; Essentials $6/channel/mo; Team $12/channel/mo",
    competitorLimitations: [
      "Per-channel billing multiplies quickly across 6–13 platforms",
      "No built-in screenshot, code card, or animated demo studio",
      "No native MCP server, CLI, or GitHub release-to-draft workflow",
      "No Dev.to or Hashnode technical blog publishing",
    ],
    studioAdvantages: [
      "Flat workspace pricing instead of per-channel billing surprises",
      "Built-in Screenshot, Code, Carousel, and Video studios",
      "13 social & developer channels including Dev.to and Hashnode",
      "Weekly Proof Digests, MCP server, CLI, and VS Code extension",
      "Tracked /r/ short links with auto-UTM and signup attribution widget",
    ],
    features: [
      { name: "Pricing Model", studio: `Flat workspace plans (Free sandbox; ${STUDIO_PRICE})`, competitor: "Per-channel ($6–$12/channel/mo)" },
      { name: "Visual Studios", studio: "Screenshot, Code, Video, Carousel built in", competitor: "Basic image upload / Canva link" },
      { name: "Developer Channels", studio: "Dev.to & Hashnode + 11 social networks", competitor: "Social networks only" },
      { name: "AI & Voice Memory", studio: "Voice DNA, 4-Angle Hooks, Anti-Slop Coach", competitor: "General AI assistant" },
      { name: "MCP & CLI", studio: "Official MCP server + `shots` CLI", competitor: "Not available" },
      { name: "Attribution Short Links", studio: "Built-in /r/ auto-UTM links & signup widget", competitor: "Basic link shortening" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Buffer is a solid generalist scheduler with a well-known free tier for up to 3 channels. Once you publish across 5+ channels—or want visual creation, GitHub proof digests, and developer workflows—Shots delivers flat pricing and a much deeper product-marketing loop.",
    faqs: [
      {
        q: "How does Shots pricing compare to Buffer across 8 channels?",
        a: "On Buffer Team ($12/channel/mo), 8 channels cost $96/mo before add-ons. Shots uses flat workspace tiers so adding Bluesky, Threads, Mastodon, Dev.to, or Hashnode never multiplies your bill.",
      },
      {
        q: "Does Shots have a free tier like Buffer?",
        a: "Yes. Shots includes a Free Starter sandbox with 1 social set, 10 scheduled posts per month, and every visual studio unlocked.",
      },
    ],
    cta: { href: "/publish", label: "Explore Shots Publish" },
  },
  {
    slug: "post-bridge",
    competitorName: "Post Bridge",
    competitorUrl: "https://post-bridge.com",
    tagline:
      "Post Bridge focuses on budget bulk cross-posting. Shots pairs cross-posting with built-in visual studios, channel-specific threads, Voice DNA, attribution, and developer MCP/CLI automation.",
    metaTitle: "Shots vs Post Bridge: Visual & Growth-Focused Alternative",
    metaDescription:
      "Compare Shots vs Post Bridge: go beyond raw cross-posting with Shots' Screenshot/Code/Video studios, Voice DNA, Anti-Slop Coach, MCP/CLI, attribution short links, and owned email.",
    keywords: [
      "post bridge alternative",
      "post-bridge vs shots",
      "shots vs post bridge",
      "cross posting tool with analytics",
    ],
    competitorPricing: "Paid tiers starting around $9/mo (Starter) and $18–$27/mo (Creator/Pro)",
    competitorLimitations: [
      "No built-in screenshot, code, or motion video creation studio",
      "No Voice DNA, Pre-Flight Anti-Slop Coach, or weekly growth briefs",
      "No GitHub release intake, VS Code extension, or MCP server",
      "No Dev.to / Hashnode publishing or owned email broadcasts",
    ],
    studioAdvantages: [
      "Free Starter sandbox to test real publishing before paying",
      "Full visual creation suite (Screenshot, Code, Carousel, Video) in the same workspace",
      "Per-channel thread adaptation, Auto-Plug, Auto-RT, and First-Comment automation",
      "Inspectable weekly Growth Briefs, auto-UTM /r/ links, and signup attribution",
      "Open source (Apache 2.0) with self-hostable Go + Next.js architecture",
    ],
    features: [
      { name: "Price", studio: `Free sandbox; ${STUDIO_PRICE}`, competitor: "From ~$9/mo (no free publish tier)" },
      { name: "Visual Creation", studio: "Built-in Screenshot, Code, Carousel & Video studios", competitor: "Upload pre-made media" },
      { name: "Writing & Voice AI", studio: "Voice DNA, 4-Angle Hooks, URL Repurposer, Anti-Slop Coach", competitor: "Basic caption editing" },
      { name: "Engagement & Growth", studio: "Auto-Plug presets, First Comment, Compliant Engagement Radar, Weekly Growth Brief", competitor: "Scheduling & basic calendar" },
      { name: "Developer Workflows", studio: "MCP server, `shots` CLI, VS Code, GitHub proof digests", competitor: "API only" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Post Bridge is a great low-cost utility if you already create all your assets elsewhere and only want simple cross-posting. Shots is for builders and teams who want creation, voice-faithful writing, audience engagement, and signup attribution in one place.",
    faqs: [
      {
        q: "Can Shots cross-post one draft to multiple networks like Post Bridge?",
        a: "Yes. Write once and customize per channel across X, LinkedIn, Bluesky, Threads, Mastodon, Instagram, TikTok, YouTube, Pinterest, Facebook, Reddit, Dev.to, and Hashnode.",
      },
    ],
    cta: { href: "/publish", label: "Try Shots Free" },
  },
  {
    slug: "hypefury",
    competitorName: "Hypefury",
    competitorUrl: "https://hypefury.com",
    tagline:
      "Hypefury pioneered X growth automations. Shots delivers clean Auto-Plug, Auto-RT, and Evergreen Winner recycling—without spammy engagement pods—plus 13 channels and built-in visual studios.",
    metaTitle: "Shots vs Hypefury: Modern Hypefury Alternative for Founders",
    metaDescription:
      "Compare Shots vs Hypefury: get Auto-Plug presets, Auto-RT, Evergreen Winner recycling, Voice DNA, built-in visual studios, 13 channels, and attribution without spammy pods.",
    keywords: [
      "hypefury alternative",
      "hypefury vs shots",
      "shots vs hypefury",
      "x growth tool alternative",
      "auto plug scheduler alternative",
    ],
    competitorPricing: "Paid tiers starting around $29/mo (Starter) and $65/mo+ (Creator/Business)",
    competitorLimitations: [
      "Higher entry price (~$29/mo+) centered heavily on X",
      "No built-in screenshot, code card, or video studio",
      "No GitHub release intake, MCP server, or developer blog publishing",
      "No owned email broadcast composer or Creator Hub subscribe page",
    ],
    studioAdvantages: [
      "Free Starter sandbox + lower Pro starting price",
      "Reusable Auto-Plug presets, Auto-RT, 1-click Move Link to Reply, and Evergreen Winner recycling",
      "Compliant Engagement Radar (HN, Bluesky, Reddit) with zero spammy auto-replies or cookie scraping",
      "Built-in Screenshot, Code, Carousel, and Video studios + 13 channels",
      "Owned Creator Hub subscribe page + Email Broadcasts + /r/ attribution links",
    ],
    features: [
      { name: "Price", studio: `Free sandbox; ${STUDIO_PRICE}`, competitor: "From ~$29/mo" },
      { name: "X Growth Automations", studio: "Auto-Plug presets, Auto-RT, Move Link to Reply, Evergreen recycling", competitor: "Auto-Plug, Auto-RT, Auto-DM, Evergreen queue" },
      { name: "Multi-Platform Depth", studio: "13 channels including LinkedIn, Bluesky, Threads, YouTube, TikTok, Dev.to, Hashnode", competitor: "X-first with secondary cross-posting" },
      { name: "Visual Studios", studio: "Screenshot, Code, Carousel, Video built in", competitor: "Not available" },
      { name: "Owned Audience & Attribution", studio: "Creator Hub subscribe, email broadcasts, /r/ auto-UTM short links", competitor: "Gumroad / CTA links" },
      { name: "Open Source", studio: "Yes (Apache 2.0)", competitor: "No" },
    ],
    verdict:
      "Hypefury is tailored for X-centric info-product creators. Shots gives software founders and product teams the clean growth mechanics that work (Auto-Plug presets, Auto-RT, Evergreen recycling, attribution) alongside visual studios, 13 channels, and developer-native workflows.",
    faqs: [
      {
        q: "Does Shots recycle evergreen winning posts like Hypefury?",
        a: "Yes. Shots surfaces your top-performing evergreen posts in Analyze so you can spin a fresh remix draft in one click without blindly reposting identical duplicates.",
      },
    ],
    cta: { href: "/publish", label: "Try Shots Free" },
  },
];

export function getComparison(slug: string): ComparisonData | undefined {
  return comparisons.find((c) => c.slug === slug);
}

export function getAllComparisonSlugs(): string[] {
  return comparisons.map((c) => c.slug);
}

/** Sourcing line shown under every competitor claim, so no price is asserted unattributed. */
export function claimsNote(comparison: ComparisonData): string {
  return `${comparison.competitorName} pricing and feature details checked on ${CLAIMS_CHECKED_LABEL} against ${comparison.competitorUrl}. Third-party plans change without notice, so confirm current pricing on their site before deciding.`;
}

/** SERP title: the brand already opens the `vs` construction, so no suffix, and the year is never hardcoded. */
export function getComparisonTitle(comparison: ComparisonData): string {
  return `${comparison.metaTitle} (${new Date().getFullYear()})`;
}
