import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import React from 'react';
import { jsx } from 'react/jsx-runtime';
import { renderToStaticMarkup } from 'react-dom/server';
import { Button } from '../components/ui/button';
import {
  CURATED_CLASSIC_GRADIENT_LIMIT,
  CURATED_IMAGE_CATEGORY_LIMIT,
  CURATED_MAGIC_GRADIENT_LIMIT,
  CURATED_MESH_GRADIENT_LIMIT,
  selectCuratedKeys,
} from '../components/editor/sections/BackgroundSection';
import { ExportPresetsSection } from '../components/editor/sections/ExportPresetsSection';
import { SectionWrapper } from '../components/editor/sections/SectionWrapper';
import { EXPORT_SIZE_PRESETS } from '../lib/export/sizes';
import { predefinedPresets } from '../components/editor/sections/QuickTemplatesSection';
import { themes } from '../components/editor/sections/ScreenshotDesignSection';
import { useImageStore } from '../lib/store';
import { aspectRatios } from '../lib/constants/aspect-ratios';
import { getAspectRatioPreset } from '../lib/aspect-ratio-utils';
import { getBackgroundStyle } from '../lib/constants/backgrounds';
import { ANIMATION_PRESETS, CATEGORY_LABELS } from '../lib/animation/presets';
import { DEFAULT_ANIMATABLE_PROPERTIES } from '../types/animation';
import { getClipLocalInterpolatedProperties } from '../lib/animation/interpolation';
import {
  hasEditorContent,
  nextInspectorOverride,
  reconcileInspectorOverride,
  resolveInspectorShown,
} from '../lib/editor/canvas-content';
import { resolveNavigationLayout } from '../lib/settings/appearance';

function buttons(node: React.ReactNode): React.ReactElement<{ onClick: () => void }>[] {
  if (!React.isValidElement<{ children?: React.ReactNode }>(node)) return [];
  if (node.type === Button) return [node as React.ReactElement<{ onClick: () => void }>];
  return React.Children.toArray(node.props.children).flatMap(buttons);
}

test('every export preset applies the advertised pixel dimensions to the export resolver', () => {
  const controls = buttons(ExportPresetsSection());
  assert.equal(controls.length, EXPORT_SIZE_PRESETS.length);
  controls.forEach((button, index) => {
    button.props.onClick();
    const resolved = getAspectRatioPreset(useImageStore.getState().selectedAspectRatio);
    assert.equal(resolved?.width, EXPORT_SIZE_PRESETS[index].width);
    assert.equal(resolved?.height, EXPORT_SIZE_PRESETS[index].height);
  });
});

test('designs and templates clear inherited filters and keep their explicit frame settings', () => {
  for (const preset of predefinedPresets) {
    useImageStore.setState(useImageStore.getInitialState());
    preset.apply();
    const appliedRatio = aspectRatios.find(
      (ratio) => ratio.id === useImageStore.getState().selectedAspectRatio
    );
    assert.ok(appliedRatio, preset.id);
    const expectedRatioText = `${appliedRatio.width}:${appliedRatio.height}`;
    assert.ok(
      preset.hint.startsWith(expectedRatioText),
      `${preset.id} hint "${preset.hint}" should advertise ${expectedRatioText}`
    );
  }
  for (const preset of [...predefinedPresets, ...themes]) {
    useImageStore.setState(useImageStore.getInitialState());
    preset.apply();
    const expected = useImageStore.getState();
    const frame = expected.imageBorder;
    const filters = expected.imageFilters;
    useImageStore.getState().setImageFilter('invert', 100);
    useImageStore.getState().setImageBorder({ opacity: 0, color: '#badbad', padding: 50 });
    preset.apply();
    const actual = useImageStore.getState();
    assert.deepEqual(actual.imageBorder, frame, preset.id);
    assert.deepEqual(actual.imageFilters, filters, preset.id);
    assert.ok(getBackgroundStyle(actual.backgroundConfig), preset.id);
  }
  predefinedPresets.find(({ id }) => id === 'social-twitter')!.apply();
  assert.equal(useImageStore.getState().imageBorder.type, 'outline-light');
  assert.equal(useImageStore.getState().imageStylePreset, 'outline');
  assert.equal(useImageStore.getState().imageBorder.opacity, 0.3);
  predefinedPresets.find(({ id }) => id === 'product-showcase')!.apply();
  assert.equal(useImageStore.getState().imageBorder.type, 'border-dark');
  assert.equal(useImageStore.getState().imageStylePreset, 'border-dark');
  assert.equal(useImageStore.getState().imageBorder.padding, 3);
});

test('new motion presets have unique IDs, visible categories and finite playable keyframes', () => {
  assert.equal(new Set(ANIMATION_PRESETS.map(({ id }) => id)).size, ANIMATION_PRESETS.length);
  for (const preset of ANIMATION_PRESETS.filter(({ category }) => category === 'bounce' || category === 'effects')) {
    assert.ok(CATEGORY_LABELS[preset.category]);
    const clip = { id: 'test', presetId: preset.id, startTime: 0, duration: preset.duration, name: preset.name };
    const tracks = preset.tracks.map((track) => ({ ...track, clipId: clip.id }));
    for (const track of tracks) {
      assert.ok(track.keyframes.length >= 2);
      assert.equal(track.keyframes[0].time, 0);
      assert.ok(track.keyframes.at(-1)!.time <= preset.duration);
    }
      for (const time of [0, preset.duration / 2, preset.duration]) {
      const values = getClipLocalInterpolatedProperties(tracks, time, preset.duration, preset.duration, DEFAULT_ANIMATABLE_PROPERTIES);
      assert.ok(Object.values(values).every(Number.isFinite), preset.id);
    }
  }
});

test('inspector visibility auto-hides on empty canvas, honors per-state toggle, and auto-resets on content transitions', () => {
  assert.equal(resolveInspectorShown(false, null), false);
  assert.equal(resolveInspectorShown(true, null), true);

  // User opens inspector on empty canvas; adding content clears stale override so clearing again stays hidden.
  const openedEmpty = nextInspectorOverride(false, false);
  assert.deepEqual(openedEmpty, { forHasContent: false, open: true });
  assert.equal(resolveInspectorShown(false, openedEmpty), true);
  const afterAdd = reconcileInspectorOverride(true, openedEmpty);
  assert.equal(afterAdd, null);
  assert.equal(resolveInspectorShown(true, afterAdd), true);
  assert.equal(resolveInspectorShown(false, afterAdd), false);

  // User hides inspector with content, then shows it again -> override clears to null,
  // so removing the screenshot auto-collapses the inspector back to empty-canvas default.
  const hiddenLoaded = nextInspectorOverride(true, true);
  assert.deepEqual(hiddenLoaded, { forHasContent: true, open: false });
  assert.equal(resolveInspectorShown(true, hiddenLoaded), false);
  const shownAgain = nextInspectorOverride(true, false);
  assert.equal(shownAgain, null);
  assert.equal(resolveInspectorShown(false, shownAgain), false);

  // While hidden on loaded canvas, clearing all content reconciles override to null,
  // so uploading a new screenshot reopens the inspector cleanly (true -> false -> true).
  const afterClear = reconcileInspectorOverride(false, hiddenLoaded);
  assert.equal(afterClear, null);
  assert.equal(resolveInspectorShown(false, afterClear), false);
  assert.equal(resolveInspectorShown(true, afterClear), true);
});

test('hasEditorContent detects empty-canvas creations and slides, and editor navigation always starts compact', () => {
  const blank = useImageStore.getInitialState();
  assert.equal(hasEditorContent(blank), false);
  assert.equal(hasEditorContent({ ...blank, uploadedImageUrl: 'blob:shot' }), true);
  assert.equal(
    hasEditorContent({
      ...blank,
      slides: [{ id: 's1', src: 'blob:s1', name: 's1.png', duration: 2 }],
    }),
    true
  );

  assert.equal(resolveNavigationLayout('expanded', 'expanded', 'editor'), 'compact');
  assert.equal(resolveNavigationLayout('dynamic', 'dynamic', 'editor'), 'compact');
  assert.equal(resolveNavigationLayout('expanded', undefined, 'page'), 'expanded');
  assert.equal(resolveNavigationLayout('expanded', 'compact', 'page'), 'compact');
});

test('SectionWrapper defaults to collapsed, supports controlled open state, and omits collapsed children from markup', () => {
  const defaultClosed = renderToStaticMarkup(
    jsx(SectionWrapper, {
      title: 'Draw & Markup',
      children: jsx('span', { children: 'Markup body' }),
    })
  );
  assert.match(defaultClosed, /aria-expanded="false"/);
  assert.match(defaultClosed, /hidden=""/);
  assert.doesNotMatch(defaultClosed, /Markup body/);

  const closed = renderToStaticMarkup(
    jsx(SectionWrapper, {
      title: 'Visual brand kits',
      open: false,
      children: jsx('span', { children: 'Kit body' }),
    })
  );
  assert.match(closed, /aria-expanded="false"/);
  assert.match(closed, /hidden=""/);
  assert.doesNotMatch(closed, /Kit body/);

  const opened = renderToStaticMarkup(
    jsx(SectionWrapper, {
      title: 'Visual brand kits',
      open: true,
      children: jsx('span', { children: 'Kit body' }),
    })
  );
  assert.match(opened, /aria-expanded="true"/);
  assert.match(opened, /Kit body/);
});

test('selectCuratedKeys caps initial background swatches while keeping active selections visible and expanding cleanly', () => {
  assert.equal(CURATED_MAGIC_GRADIENT_LIMIT, 12);
  assert.equal(CURATED_CLASSIC_GRADIENT_LIMIT, 12);
  assert.equal(CURATED_MESH_GRADIENT_LIMIT, 6);
  assert.equal(CURATED_IMAGE_CATEGORY_LIMIT, 8);

  const keys = Array.from({ length: 30 }, (_, index) => `grad_${index}`);
  const initial = selectCuratedKeys(keys, 12, null, false);
  assert.equal(initial.length, 12);
  assert.deepEqual(initial, keys.slice(0, 12));

  const withHiddenActive = selectCuratedKeys(keys, 12, 'grad_25', false);
  assert.equal(withHiddenActive.length, 12);
  assert.ok(withHiddenActive.includes('grad_25'));

  const expanded = selectCuratedKeys(keys, 12, null, true);
  assert.equal(expanded.length, 30);
});

test('UX-4 editor declutter contracts stay intact across shell scale, Publish label, View menu, and docked AI trigger', () => {
  const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..');
  const shellCss = readFileSync(resolve(webRoot, 'components/platform-shell/platform-shell.css'), 'utf8');
  assert.doesNotMatch(shellCss, /font-size:\s*80%/);

  const publishButton = readFileSync(
    resolve(webRoot, 'components/editor/publish/PublishButton.tsx'),
    'utf8'
  );
  assert.match(publishButton, /hidden lg:inline/);
  assert.doesNotMatch(publishButton, /hidden xl:inline/);

  const platformLayer = readFileSync(
    resolve(webRoot, 'components/editor-ai/EditorPlatformLayer.tsx'),
    'utf8'
  );
  assert.match(platformLayer, /editor-inspector-ai-slot/);
  assert.doesNotMatch(platformLayer, /fixed bottom-20/);

  const header = readFileSync(resolve(webRoot, 'components/editor/EditorHeader.tsx'), 'utf8');
  assert.match(header, /Safe zone/);
  assert.match(header, /Include guides in exports/);
  assert.match(header, /Ruler interval/);
  assert.doesNotMatch(header, /invisible w-16/);
});
