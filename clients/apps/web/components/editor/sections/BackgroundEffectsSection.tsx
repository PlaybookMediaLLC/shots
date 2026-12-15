"use client";

import * as React from "react";
import { SectionWrapper } from "./SectionWrapper";
import { Slider } from '@/components/ui/slider'
import { useImageStore } from "@/lib/store";
import { useShallow } from "zustand/react/shallow";
import { cn } from "@/lib/utils";

import { Button } from '@/components/ui/button'

export function BackgroundEffectsSection() {
  const { backgroundNoise, setBackgroundNoise, backgroundBlur, setBackgroundBlur, pattern, setPattern } = useImageStore(
    useShallow((state) => ({
      backgroundNoise: state.backgroundNoise,
      setBackgroundNoise: state.setBackgroundNoise,
      backgroundBlur: state.backgroundBlur,
      setBackgroundBlur: state.setBackgroundBlur,
      pattern: state.pattern,
      setPattern: state.setPattern,
    }))
  );

  return (
    <SectionWrapper title="Background Effects" defaultOpen={false}>
      <div className="space-y-3">
        <Slider
          value={[backgroundBlur]}
          onValueChange={(value) => setBackgroundBlur(value[0])}
          min={0}
          max={50}
          step={1}
          label="Background Blur"
          valueDisplay={`${backgroundBlur}px`}
        />

        <Slider
          value={[backgroundNoise]}
          onValueChange={(value) => setBackgroundNoise(value[0])}
          min={0}
          max={100}
          step={1}
          label="Background Grain"
          valueDisplay={`${backgroundNoise}%`}
        />

        {/* Pattern Overlay */}
        <div className="space-y-2">
          <p className="text-[0.625rem] font-semibold uppercase tracking-widest text-muted-foreground">
            Pattern
          </p>
          <div className="flex gap-1">
            {[
              { id: "none", label: "Off" },
              { id: "grid", label: "Grid" },
              { id: "dots", label: "Dots" },
              { id: "lines", label: "Lines" },
            ].map((p) => (
              <Button variant="custom" size={null}
                key={p.id}
                onClick={() =>
                  setPattern({
                    enabled: p.id !== "none",
                    type: p.id,
                    scale: pattern.scale,
                    spacing: pattern.spacing,
                    color: pattern.color,
                    rotation: pattern.rotation,
                    blur: pattern.blur,
                    opacity: pattern.opacity,
                  })
                }
                className={cn(
                  "flex-1 py-1.5 rounded-md text-[0.625rem] font-medium transition-all border",
                  (p.id === "none" && !pattern.enabled) ||
                    (p.id === pattern.type && pattern.enabled)
                    ? "bg-primary/10 border-primary/30 text-primary"
                    : "bg-muted/50 border-border/30 text-muted-foreground hover:bg-accent"
                )}
              >
                {p.label}
              </Button>
            ))}
          </div>
          {pattern.enabled && (
            <>
              <Slider
                value={[pattern.spacing]}
                onValueChange={(v) => setPattern({ spacing: v[0] })}
                min={5}
                max={60}
                step={1}
                label="Spacing"
                valueDisplay={`${pattern.spacing}px`}
              />
              <Slider
                value={[Math.round(pattern.opacity * 100)]}
                onValueChange={(v) => setPattern({ opacity: v[0] / 100 })}
                min={5}
                max={100}
                step={1}
                label="Pattern Opacity"
                valueDisplay={`${Math.round(pattern.opacity * 100)}%`}
              />
            </>
          )}
        </div>
      </div>
    </SectionWrapper>
  );
}
