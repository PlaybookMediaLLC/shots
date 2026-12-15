import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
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
import {
  BLUR_REGION_STRENGTH,
  BLUR_REGION_STYLES,
} from '../components/editor/sections/AnnotateSection';
import {
  DEFAULT_OVERLAY_SIZE,
  LOCAL_OBJECT_ITEMS,
} from '../components/editor/sections/ImageOverlaySection';
import { EXPORT_SIZE_PRESETS, PLATFORM_SIZE_LABELS } from '../lib/export/sizes';
import { predefinedPresets } from '../components/editor/sections/QuickTemplatesSection';
import { socialSections } from '../components/aspect-ratio/aspect-ratio-picker';
import { useImageStore } from '../lib/store';
import { aspectRatios } from '../lib/constants/aspect-ratios';
import { ASPECT_RATIO_PRESETS } from '../lib/constants';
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
  for (const preset of predefinedPresets) {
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
  assert.ok(predefinedPresets.some(({ id }) => id === 'vintage-film'));
  assert.ok(predefinedPresets.some(({ id }) => id === 'polaroid-photo'));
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

test('UX-5 consolidates presets/themes, enforces one canonical home per control, and unifies naming & motion', () => {
  const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..');

  // 1. Retired duplicate Design Themes; clear Workspace Brand vs Personal Presets labeling.
  assert.equal(existsSync(resolve(webRoot, 'components/editor/sections/ScreenshotDesignSection.tsx')), false);
  const panelTabs = readFileSync(resolve(webRoot, 'components/editor/panels/panel-tabs.tsx'), 'utf8');
  assert.doesNotMatch(panelTabs, /ScreenshotDesignSection/);
  const quickTemplates = readFileSync(resolve(webRoot, 'components/editor/sections/QuickTemplatesSection.tsx'), 'utf8');
  assert.doesNotMatch(quickTemplates, /linear-gradient\(135deg,\s*#d946ef,\s*#06b6d4\)/i);
  const brandSection = readFileSync(resolve(webRoot, 'components/editor/brand/BrandSection.tsx'), 'utf8');
  assert.match(brandSection, /Workspace Brand/);
  const presetSection = readFileSync(resolve(webRoot, 'components/editor/presets/PresetLibrarySection.tsx'), 'utf8');
  assert.match(presetSection, /Personal Presets/);

  // 2. One canonical home for Scale + Position (Size & Position in Edit; 3D strictly tilt/perspective).
  const borderSection = readFileSync(resolve(webRoot, 'components/editor/sections/BorderSection.tsx'), 'utf8');
  assert.doesNotMatch(borderSection, /imageScale|ScaleSlider/);
  const positionSection = readFileSync(resolve(webRoot, 'components/editor/sections/ImagePositionSection.tsx'), 'utf8');
  assert.match(positionSection, /title="Size & Position"/);
  assert.match(positionSection, /imageScale/);
  const transformControls = readFileSync(resolve(webRoot, 'components/editor/panels/transform-motion-controls.tsx'), 'utf8');
  assert.doesNotMatch(transformControls, /ZoomSlider|SNAP_POINTS|perspective3D\.scale\)/);

  // 3. Single meshGradients source (removed from BackgroundEffectsSection).
  const bgEffects = readFileSync(resolve(webRoot, 'components/editor/sections/BackgroundEffectsSection.tsx'), 'utf8');
  assert.doesNotMatch(bgEffects, /meshGradients/);

  // 4. Unified Assets & Stickers in Design; Layers strictly layer stack with one reorder toolbar.
  assert.equal(DEFAULT_OVERLAY_SIZE, 200);
  assert.equal(LOCAL_OBJECT_ITEMS.length, 25);
  const overlaySection = readFileSync(resolve(webRoot, 'components/editor/sections/ImageOverlaySection.tsx'), 'utf8');
  assert.match(overlaySection, /title="Assets & Stickers"/);
  assert.match(overlaySection, /LOCAL_OBJECT_ITEMS/);
  const depthSection = readFileSync(resolve(webRoot, 'components/editor/sections/DepthSection.tsx'), 'utf8');
  assert.doesNotMatch(depthSection, /title="3D Objects"|Upload Image|LOCAL_OBJECT_ITEMS/);
  assert.equal((depthSection.match(/data-layer-reorder-toolbar/g) ?? []).length, 1);

  // 5. Unified Blur/Redact naming & range; no double-rendered AnnotateSection inside SelectionInspector.
  assert.deepEqual(
    BLUR_REGION_STYLES.map((style) => style.label),
    ['Pixelate', 'Blur']
  );
  assert.deepEqual(BLUR_REGION_STRENGTH, { max: 30, min: 2, step: 1 });
  const inspector = readFileSync(resolve(webRoot, 'components/editor/panels/SelectionInspector.tsx'), 'utf8');
  assert.doesNotMatch(inspector, /<AnnotateSection/);
  assert.match(inspector, /<AnnotationProperties/);
  assert.match(inspector, /BLUR_REGION_STYLES/);
  assert.match(inspector, /BLUR_REGION_STRENGTH/);

  // 6. Consolidated platform size names (Twitter/Tweet -> X / X post / X banner).
  assert.equal(PLATFORM_SIZE_LABELS.xPost, 'X post');
  const xSection = socialSections.find((section) => section.name === 'X');
  assert.ok(xSection);
  assert.equal(socialSections.some((section) => section.name === 'Twitter'), false);
  assert.ok(xSection.presets.some((preset) => preset.label === 'X post'));
  assert.ok(xSection.presets.some((preset) => preset.label === 'X banner'));
  assert.equal(aspectRatios.some((ratio) => /twitter/i.test(ratio.name)), false);
  assert.equal(ASPECT_RATIO_PRESETS.some((preset) => /twitter/i.test(preset.name)), false);

  // 7. Immediate Frame apply with undo support (no 2-step browsing state).
  const frameSection = readFileSync(resolve(webRoot, 'components/editor/panels/FrameSection.tsx'), 'utf8');
  assert.doesNotMatch(frameSection, /browsing|Browsing|Apply .* frame/);
  assert.match(frameSection, /withHistoryStep\(\(\) => chooseFrame/);

  // 8. Unified Motion timeline hides legacy AnimationTrack when empty and clears both models together.
  const timelineEditor = readFileSync(resolve(webRoot, 'components/timeline/TimelineEditor.tsx'), 'utf8');
  assert.match(timelineEditor, /\{hasLegacyClips \?/);
  const timelineControls = readFileSync(resolve(webRoot, 'components/timeline/TimelineControls.tsx'), 'utf8');
  assert.match(timelineControls, /hasMotionContent\(motion\)/);
  assert.match(timelineControls, /emptyMotion\(\)/);
});

test('UX-7 inline crop/bg helper preserves undo history and updates active slide & linked mockups', async () => {
  const { buildDerivedScreenshotName, commitProcessedScreenshot } = await import(
    '../components/editor/tools/replace-main-screenshot'
  );

  assert.equal(buildDerivedScreenshotName('release-hero.png', 'cropped'), 'release-hero-cropped.png');
  assert.equal(
    buildDerivedScreenshotName('release-hero-cropped.png', 'cropped'),
    'release-hero-cropped.png'
  );
  assert.equal(buildDerivedScreenshotName('photo.webp', 'cutout'), 'photo-cutout.png');
  assert.equal(buildDerivedScreenshotName(null, 'cutout'), 'screenshot-cutout.png');

  useImageStore.setState({
    ...useImageStore.getInitialState(),
    activeSlideId: 'slide-1',
    imageName: 'dashboard.png',
    slides: [{ duration: 3, id: 'slide-1', name: 'dashboard.png', src: 'blob:original-shot' }],
    uploadedImageUrl: 'blob:original-shot',
  });
  useImageStore.temporal.getState().clear();

  const next = commitProcessedScreenshot(
    new Blob([new Uint8Array([137, 80, 78, 71])], { type: 'image/png' }),
    'cropped'
  );
  assert.equal(next.name, 'dashboard-cropped.png');
  assert.equal(useImageStore.getState().uploadedImageUrl, next.url);
  assert.equal(useImageStore.getState().slides[0]?.src, next.url);

  useImageStore.temporal.getState().undo();
  assert.equal(useImageStore.getState().uploadedImageUrl, 'blob:original-shot');
  assert.equal(useImageStore.getState().slides[0]?.src, 'blob:original-shot');
});

test('UX-7 retires dead legacy editors, wires inline editor tools, rationalizes /create, and aligns studio headers', () => {
  const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..');
  const repoRoot = resolve(webRoot, '../../..');

  // 1. ADR exists with shared header grammar and persistence contract.
  const adrPath = resolve(repoRoot, 'docs/adr/editor-studio-consolidation.md');
  assert.equal(existsSync(adrPath), true);
  const adr = readFileSync(adrPath, 'utf8');
  assert.match(adr, /StudioHeader\.tsx/);
  assert.match(adr, /Cloud-Autosave \+ Local-Draft/i);

  // 2. Confirmed dead legacy editors are deleted.
  assert.equal(
    existsSync(resolve(webRoot, 'components/store-screenshots/StoreScreenshotWorkspace.tsx')),
    false
  );
  assert.equal(existsSync(resolve(webRoot, 'components/code-image/CodeImageEditor.tsx')), false);
  assert.equal(
    existsSync(resolve(webRoot, 'components/code-image/CodeImageEditorLoader.tsx')),
    false
  );

  // 3. AdjustSection wires inline Crop & Background Removal.
  const adjustSection = readFileSync(
    resolve(webRoot, 'components/editor/sections/AdjustSection.tsx'),
    'utf8'
  );
  assert.match(adjustSection, /InlineCropDialog/);
  assert.match(adjustSection, /InlineRemoveBgButton/);

  // 4. /create groups into Core Editors (including Video Studio) vs Quick Utilities.
  const createPage = readFileSync(resolve(webRoot, 'app/[locale]/create/page.tsx'), 'utf8');
  assert.match(createPage, /Core Editors/);
  assert.match(createPage, /Quick Utilities/);
  assert.match(createPage, /\/create\/video/);

  // 5. All 5 secondary studio headers follow the shared 3-zone header contract.
  for (const [relativePath, marker] of [
    ['components/canvas-workspace/CanvasHeader.tsx', 'data-studio-header="canvas"'],
    ['components/code-studio/CodeStudio.tsx', 'data-studio-header="code"'],
    ['components/code-image/EditorShell.tsx', 'data-studio-header="tweet"'],
    ['components/video-studio/VideoStudioApp.tsx', 'data-studio-header="video"'],
    ['components/creative-sets/StorySetEditor.tsx', 'data-studio-header="story-set"'],
  ] as const) {
    const content = readFileSync(resolve(webRoot, relativePath), 'utf8');
    assert.ok(content.includes(marker), `${relativePath} missing ${marker}`);
  }
});

test('UX-7 inline crop geometry honors locked aspect ratio on height edits and handle drags', async () => {
  const { resizeCropRect, updateCropDimension } = await import(
    '../components/editor/tools/crop-geometry'
  );
  const source = { height: 900, width: 1600 };
  const initial = { height: 900, width: 1600, x: 0, y: 0 };

  // Editing height under 16:9 derives width = round(height * 16 / 9) instead of reverting height
  const edited16x9 = updateCropDimension(initial, 'height', '450', source, 16 / 9);
  assert.deepEqual(edited16x9, { height: 450, width: 800, x: 0, y: 0 });

  // Editing height under 1:1 produces a matching square inside source bounds
  const squareStart = { height: 600, width: 600, x: 100, y: 100 };
  const edited1x1 = updateCropDimension(squareStart, 'height', '400', source, 1);
  assert.deepEqual(edited1x1, { height: 400, width: 400, x: 100, y: 100 });

  // Oversized locked height clamps cleanly to source dimensions while preserving ratio
  const clamped = updateCropDimension(initial, 'height', '2000', source, 16 / 9);
  assert.deepEqual(clamped, { height: 900, width: 1600, x: 0, y: 0 });

  // Free mode edits height independently without changing width
  const freeEdit = updateCropDimension(initial, 'height', '450', source, null);
  assert.deepEqual(freeEdit, { height: 450, width: 1600, x: 0, y: 0 });

  // Dragging south handle under 16:9 adjusts width proportionally
  const draggedS = resizeCropRect(initial, 's', 0, -450, source, 16 / 9);
  assert.deepEqual(draggedS, { height: 450, width: 800, x: 0, y: 0 });

  // Dragging east handle under 1:1 adjusts height proportionally
  const draggedE = resizeCropRect(squareStart, 'e', -200, 0, source, 1);
  assert.deepEqual(draggedE, { height: 400, width: 400, x: 100, y: 100 });
});
