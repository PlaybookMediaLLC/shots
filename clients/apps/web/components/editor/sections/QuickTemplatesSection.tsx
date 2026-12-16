"use client";

import * as React from "react";
import { MagicWandIcon as MagicWand01Icon } from "@phosphor-icons/react/dist/ssr/MagicWand";
import { useImageStore, withHistoryStep } from "@/lib/store";
import { toast } from "sonner";
import { Button } from '@/components/ui/button'
import { SectionWrapper } from "./SectionWrapper";

export const predefinedPresets = [
  {
    id: "social-instagram",
    name: "Instagram Story",
    hint: "9:16 · Vibrant",
    apply: () => {
      const store = useImageStore.getState();
      store.resetImageFilters();
      store.setImageBorder({ ...useImageStore.getInitialState().imageBorder, opacity: 1 });
      store.setImageStylePreset("border-light");
      store.setAspectRatio("9_16");
      store.setImageBorder({ enabled: true, type: "border-light", width: 2, color: "#ffffff", padding: 2 });
      store.setImageShadow({ enabled: true, blur: 25, offsetX: 0, offsetY: 10, spread: 4, color: "rgba(0,0,0,0.5)", opacity: 0.4 });
      store.setBorderRadius(16);
      store.setBackgroundConfig({ type: "gradient", value: "vibrant_orange_pink", opacity: 1 });
    },
  },
  {
    id: "social-twitter",
    name: "X post",
    hint: "16:9 · Clean",
    apply: () => {
      const store = useImageStore.getState();
      store.resetImageFilters();
      store.setImageBorder({ ...useImageStore.getInitialState().imageBorder, opacity: 1 });
      store.setImageStylePreset("outline");
      store.setAspectRatio("16_9");
      store.setImageBorder({ enabled: true, type: "outline-light", width: 1, color: "#ffffff", padding: 0.5, opacity: 0.3 });
      store.setImageShadow({ enabled: true, blur: 20, offsetX: 0, offsetY: 6, spread: 2, color: "rgba(0,0,0,0.35)", opacity: 0.3 });
      store.setBorderRadius(8);
    },
  },
  {
    id: "product-showcase",
    name: "Product Showcase",
    hint: "4:3 · Dark",
    apply: () => {
      const store = useImageStore.getState();
      store.resetImageFilters();
      store.setImageBorder({ ...useImageStore.getInitialState().imageBorder, opacity: 1 });
      store.setImageStylePreset("border-dark");
      store.setAspectRatio("4_3");
      store.setImageBorder({ enabled: true, type: "border-dark", width: 3, color: "#1a1a2e", padding: 3 });
      store.setImageShadow({ enabled: true, blur: 40, offsetX: 0, offsetY: 15, spread: 6, color: "rgba(0,0,0,0.6)", opacity: 0.5 });
      store.setBorderRadius(12);
      store.setBackgroundConfig({ type: "solid", value: "#0f0f1a", opacity: 1 });
    },
  },
  {
    id: "minimal-clean",
    name: "Minimal Clean",
    hint: "3:2 · Light",
    apply: () => {
      const store = useImageStore.getState();
      store.resetImageFilters();
      store.setImageBorder({ ...useImageStore.getInitialState().imageBorder, opacity: 1 });
      store.setImageStylePreset("outline");
      store.setAspectRatio("3_2");
      store.setImageBorder({ enabled: true, type: "outline-light", width: 1, color: "#e5e7eb", padding: 1, opacity: 0.4 });
      store.setImageShadow({ enabled: false, blur: 0, offsetX: 0, offsetY: 0, spread: 0, color: "rgba(0,0,0,0)", opacity: 0 });
      store.setBorderRadius(6);
      store.setBackgroundConfig({ type: "solid", value: "#f9fafb", opacity: 1 });
    },
  },
  {
    id: "dark-premium",
    name: "Dark Premium",
    hint: "16:9 · Obsidian",
    apply: () => {
      const store = useImageStore.getState();
      store.resetImageFilters();
      store.setImageBorder({ ...useImageStore.getInitialState().imageBorder, opacity: 1 });
      store.setImageStylePreset("border-dark");
      store.setAspectRatio("16_9");
      store.setImageBorder({ enabled: true, type: "border-dark", width: 1, color: "#2d2d3d", padding: 2 });
      store.setImageShadow({ enabled: true, blur: 50, offsetX: 0, offsetY: 20, spread: 8, color: "rgba(0,0,0,0.8)", opacity: 0.6 });
      store.setBorderRadius(10);
      store.setBackgroundConfig({ type: "solid", value: "#0a0a0f", opacity: 1 });
    },
  },
  {
    id: "vibrant-gradient",
    name: "Vibrant Glass",
    hint: "4:5 · Gradient",
    apply: () => {
      const store = useImageStore.getState();
      store.resetImageFilters();
      store.setImageBorder({ ...useImageStore.getInitialState().imageBorder, opacity: 1 });
      store.setImageStylePreset("glass-light");
      store.setAspectRatio("4_5");
      store.setImageBorder({ enabled: true, type: "glass-light", width: 1, padding: 1, opacity: 0.25 });
      store.setImageShadow({ enabled: true, blur: 30, offsetX: 0, offsetY: 12, spread: 5, color: "rgba(0,0,0,0.5)", opacity: 0.4 });
      store.setBorderRadius(18);
      store.setBackgroundConfig({ type: "gradient", value: "cyan_magenta", opacity: 1 });
    },
  },
  {
    id: "vintage-film",
    name: "Vintage",
    hint: "4:3 · Warm film",
    apply: () => {
      const store = useImageStore.getState();
      store.resetImageFilters();
      store.setImageBorder({ ...useImageStore.getInitialState().imageBorder, opacity: 1 });
      store.setImageStylePreset("default");
      store.setAspectRatio("4_3");
      store.setImageBorder({ enabled: true, type: "photograph", width: 12, color: "#ffffff", padding: 3 });
      store.setImageShadow({ enabled: true, blur: 25, offsetX: 3, offsetY: 8, spread: 4, color: "rgba(0,0,0,0.5)", opacity: 0.45 });
      store.setBorderRadius(4);
      store.setImageFilter("sepia", 40);
      store.setImageFilter("saturate", 80);
      store.setBackgroundConfig({ type: "solid", value: "#faf6f0", opacity: 1 });
    },
  },
  {
    id: "polaroid-photo",
    name: "Polaroid",
    hint: "1:1 · Instant photo",
    apply: () => {
      const store = useImageStore.getState();
      store.resetImageFilters();
      store.setImageBorder({ ...useImageStore.getInitialState().imageBorder, opacity: 1 });
      store.setImageStylePreset("default");
      store.setAspectRatio("1_1");
      store.setImageBorder({ enabled: true, type: "photograph", width: 20, color: "#ffffff", padding: 4, title: "polaroid moment" });
      store.setImageShadow({ enabled: true, blur: 30, offsetX: 2, offsetY: 10, spread: 4, color: "rgba(0,0,0,0.4)", opacity: 0.5 });
      store.setBorderRadius(2);
      store.setImageFilter("contrast", 110);
      store.setImageFilter("saturate", 105);
    },
  },
];

function randomPreset() {
  const preset = predefinedPresets[Math.floor(Math.random() * predefinedPresets.length)];
  withHistoryStep(preset.apply);
  return preset;
}

export function QuickTemplatesSection({
  defaultOpen = true,
  showTemplatesAction = false,
}: {
  defaultOpen?: boolean;
  showTemplatesAction?: boolean;
} = {}) {
  const showTemplates = useImageStore((state) => state.showTemplates);
  const setShowTemplates = useImageStore((state) => state.setShowTemplates);

  const handleRandom = () => {
    const applied = randomPreset();
    toast.success(`Applied: ${applied.name}`, { duration: 2000 });
  };

  return (
    <SectionWrapper
      title="Templates & Looks"
      defaultOpen={defaultOpen}
      action={
        showTemplatesAction ? (
          <Button
            variant="custom"
            size={null}
            type="button"
            id="editor-templates-trigger"
            aria-expanded={showTemplates}
            aria-label="Templates"
            onClick={() => setShowTemplates(!showTemplates)}
            className="flex items-center gap-1 px-2 h-8 rounded-md bg-muted/60 hover:bg-accent text-xs font-medium text-muted-foreground hover:text-foreground transition-all"
          >
            <MagicWand01Icon size={13} />
            <span>Templates</span>
          </Button>
        ) : undefined
      }
    >
      <div className="space-y-2.5">
        <div className="grid grid-cols-2 gap-1.5">
          {predefinedPresets.map((preset) => (
            <Button
              variant="custom"
              size={null}
              key={preset.id}
              type="button"
              onClick={() => withHistoryStep(preset.apply)}
              className="min-h-8 px-2.5 py-2 rounded-lg border border-border/30 hover:border-border/60 hover:bg-accent/50 transition-all text-left active:scale-[0.98]"
            >
              <p className="text-xs font-medium text-foreground leading-snug">{preset.name}</p>
              <p className="text-[0.6875rem] text-muted-foreground mt-0.5">{preset.hint}</p>
            </Button>
          ))}
        </div>

        <Button
          variant="custom"
          size={null}
          type="button"
          onClick={handleRandom}
          className="flex w-full items-center justify-center gap-1.5 px-2.5 h-8 rounded-md bg-muted/60 hover:bg-accent text-xs font-medium text-muted-foreground hover:text-foreground transition-all"
        >
          <svg
            aria-hidden="true"
            width="12"
            height="12"
            viewBox="0 0 16 16"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          >
            <path d="M12 2h2v4M14 2l-4.5 4.5M14 14h2v-4M16 14l-5.5-5.5M2 4h2v4M4 4L1 8M2 12h2v-4M4 12L1 9" />
          </svg>
          Random preset
        </Button>
      </div>
    </SectionWrapper>
  );
}
