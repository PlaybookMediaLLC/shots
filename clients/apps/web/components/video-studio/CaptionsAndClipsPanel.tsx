'use client'

import * as React from 'react'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { FileDropZone } from '@/components/ui/file-drop-zone'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Slider } from '@/components/ui/slider'
import { Textarea } from '@/components/ui/textarea'
import type { CaptionItem, CaptionStyle } from '@/lib/animation/motion-schema'
import { downloadBlob } from '@/lib/image-tools/download'
import {
  formatSrt,
  formatSubtitleTimestamp,
  formatVtt,
  parseSubtitles,
  type CaptionTranslation,
} from '@/lib/video-studio/subtitles'
import { extractAudioForTranscription } from '@/lib/video-studio/ffmpeg-processor'
import type { ClipSegment } from '@/lib/video-studio/recipe'

const TRANSLATION_LANGUAGES = [
  { code: 'es', label: 'Spanish (es)' },
  { code: 'fr', label: 'French (fr)' },
  { code: 'de', label: 'German (de)' },
  { code: 'pt', label: 'Portuguese (pt)' },
  { code: 'ja', label: 'Japanese (ja)' },
  { code: 'ko', label: 'Korean (ko)' },
  { code: 'zh', label: 'Chinese (zh)' },
] as const

export interface RepurposeClipDraft {
  id: string
  title: string
  startMs: number
  endMs: number
  rationale?: string
  preservedClaim?: string
  selected: boolean
}

export interface CaptionsAndClipsPanelProps {
  sourceFile: File | null
  durationMs: number
  captions: readonly CaptionItem[]
  onCaptionsChange: (items: CaptionItem[]) => void
  captionStyle: CaptionStyle
  onCaptionStyleChange: (style: CaptionStyle) => void
  burnInCaptions: boolean
  onBurnInCaptionsChange: (enabled: boolean) => void
  translations: readonly CaptionTranslation[]
  onTranslationsChange: (next: CaptionTranslation[]) => void
  clips: readonly RepurposeClipDraft[]
  onClipsChange: (next: RepurposeClipDraft[]) => void
  onApplyClipToSegments: (segments: ClipSegment[]) => void
}

async function blobToBase64(blob: Blob): Promise<string> {
  const buffer = await blob.arrayBuffer()
  const bytes = new Uint8Array(buffer)
  let binary = ''
  const chunkSize = 0x8000
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize))
  }
  return btoa(binary)
}

/**
 * Captions, SRT/WebVTT import/export, reviewable translation, burned-in caption
 * styling, and multi-clip highlight repurposing panel.
 */
export function CaptionsAndClipsPanel({
  sourceFile,
  durationMs,
  captions,
  onCaptionsChange,
  captionStyle,
  onCaptionStyleChange,
  burnInCaptions,
  onBurnInCaptionsChange,
  translations,
  onTranslationsChange,
  clips,
  onClipsChange,
  onApplyClipToSegments,
}: CaptionsAndClipsPanelProps) {
  const [transcribing, setTranscribing] = React.useState(false)
  const [translating, setTranslating] = React.useState(false)
  const [suggesting, setSuggesting] = React.useState(false)
  const [targetLang, setTargetLang] = React.useState<string>('es')
  const [activeTranslationLang, setActiveTranslationLang] = React.useState<string | null>(null)
  const [aiStatusNote, setAiStatusNote] = React.useState<string | null>(null)

  const handleTranscribe = async () => {
    if (!sourceFile) return
    setTranscribing(true)
    setAiStatusNote(null)
    try {
      const { audio, mediaType } = await extractAudioForTranscription(sourceFile)
      const base64 = await blobToBase64(audio)
      const res = await fetch('/api/v1/video/transcribe', {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({
          audio: base64,
          mediaType,
          durationMs: Math.max(1_000, Math.round(durationMs || 10_000)),
        }),
      })
      const data = (await res.json()) as {
        items?: CaptionItem[]
        error?: string
        message?: string
      }
      if (!res.ok) {
        const msg = data.error || data.message || 'AI transcription is unavailable right now.'
        setAiStatusNote(
          `${msg} You can still import an SRT/WebVTT file or add caption cues manually below.`
        )
        toast.error(msg)
        return
      }
      if (Array.isArray(data.items) && data.items.length > 0) {
        onCaptionsChange(data.items)
        toast.success(`Generated ${data.items.length} editable caption cues.`)
      } else {
        setAiStatusNote('No speech was detected. Add captions manually or import an SRT/VTT file.')
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Transcription failed.'
      setAiStatusNote(`${msg} Manual caption editing and SRT/VTT import remain available.`)
      toast.error(msg)
    } finally {
      setTranscribing(false)
    }
  }

  const handleTranslate = async () => {
    if (captions.length === 0) {
      toast.error('Add or generate source captions before translating.')
      return
    }
    setTranslating(true)
    setAiStatusNote(null)
    try {
      const meta = TRANSLATION_LANGUAGES.find((l) => l.code === targetLang)
      const res = await fetch('/api/v1/video/translate-captions', {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({
          items: captions,
          targetLanguage: targetLang,
          targetLanguageLabel: meta?.label ?? targetLang,
        }),
      })
      const data = (await res.json()) as {
        language?: string
        items?: CaptionItem[]
        error?: string
        message?: string
      }
      if (!res.ok || !Array.isArray(data.items)) {
        const msg = data.error || data.message || 'Translation is unavailable.'
        setAiStatusNote(msg)
        toast.error(msg)
        return
      }
      const next: CaptionTranslation = {
        language: targetLang,
        label: meta?.label ?? targetLang,
        reviewed: false,
        items: data.items,
      }
      const filtered = translations.filter((t) => t.language !== targetLang)
      onTranslationsChange([...filtered, next])
      setActiveTranslationLang(targetLang)
      toast.success(`Translated ${data.items.length} cues to ${next.label} for your review.`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Translation failed.')
    } finally {
      setTranslating(false)
    }
  }

  const handleSuggestHighlights = async () => {
    if (captions.length === 0) {
      toast.error('Generate or import captions first, or add manual clips below.')
      return
    }
    setSuggesting(true)
    setAiStatusNote(null)
    try {
      const res = await fetch('/api/v1/video/suggest-highlights', {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({
          items: captions,
          durationMs: Math.max(1_000, Math.round(durationMs || 60_000)),
          targetCount: 3,
          maxClipSeconds: 45,
        }),
      })
      const data = (await res.json()) as {
        suggestions?: {
          id: string
          title: string
          startMs: number
          endMs: number
          rationale: string
          preservedClaim: string
        }[]
        error?: string
        message?: string
      }
      if (!res.ok || !Array.isArray(data.suggestions)) {
        const msg = data.error || data.message || 'Highlight suggestions are unavailable.'
        setAiStatusNote(`${msg} You can add manual short clips below.`)
        toast.error(msg)
        return
      }
      const nextClips: RepurposeClipDraft[] = data.suggestions.map((s) => ({
        ...s,
        selected: true,
      }))
      onClipsChange([...clips, ...nextClips])
      toast.success(`Added ${nextClips.length} suggested highlight clips for review.`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not suggest highlights.')
    } finally {
      setSuggesting(false)
    }
  }

  const addManualCue = () => {
    const lastEnd = captions.length > 0 ? captions[captions.length - 1]!.end : 0
    const start = Math.min(Math.max(0, lastEnd), Math.max(0, durationMs - 500))
    const end = Math.min(durationMs || start + 3_000, start + 3_000)
    onCaptionsChange([
      ...captions,
      {
        id: `cue-${Date.now()}`,
        start: Math.round(start),
        end: Math.round(Math.max(start + 500, end)),
        text: 'New caption cue',
      },
    ])
  }

  const addManualClip = () => {
    const clipLen = Math.min(30_000, Math.max(5_000, durationMs || 30_000))
    const offset =
      clips.length > 0 ? Math.min(durationMs - 2_000, clips[clips.length - 1]!.endMs) : 0
    const startMs = Math.max(0, Math.round(offset))
    const endMs = Math.min(Math.round(durationMs || clipLen), startMs + Math.round(clipLen))
    onClipsChange([
      ...clips,
      {
        id: `clip-${Date.now()}`,
        title: `Short clip ${clips.length + 1}`,
        startMs,
        endMs: Math.max(startMs + 1_000, endMs),
        selected: true,
      },
    ])
  }

  const activeTranslation = translations.find((t) => t.language === activeTranslationLang) ?? null

  return (
    <div className="grid gap-6" data-testid="video-captions-clips-panel">
      {/* Section 1: Transcript & Captions */}
      <div className="grid gap-4 rounded-xl border border-border/70 bg-card/70 p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-semibold text-foreground">
              Transcript &amp; Timed Captions
            </h3>
            <p className="text-xs text-muted-foreground">
              Generate from audio, import SRT/WebVTT, edit timing, burn in styled captions, or
              export native sidecar tracks (LinkedIn English SRT, YouTube SRT/VTT, Bluesky WebVTT).
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              disabled={!sourceFile || transcribing}
              onClick={() => void handleTranscribe()}
              size="sm"
              variant="secondary"
            >
              {transcribing ? 'Transcribing…' : 'Auto-transcribe audio'}
            </Button>
            <Button onClick={addManualCue} size="sm" variant="outline">
              + Add cue
            </Button>
            <Button
              disabled={captions.length === 0}
              onClick={() =>
                downloadBlob(
                  new Blob([formatSrt(captions)], { type: 'application/x-subrip' }),
                  'captions.srt'
                )
              }
              size="sm"
              variant="outline"
            >
              Export SRT
            </Button>
            <Button
              disabled={captions.length === 0}
              onClick={() =>
                downloadBlob(new Blob([formatVtt(captions)], { type: 'text/vtt' }), 'captions.vtt')
              }
              size="sm"
              variant="outline"
            >
              Export WebVTT
            </Button>
          </div>
        </div>

        {aiStatusNote ? (
          <p className="rounded border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-800 dark:text-amber-200">
            {aiStatusNote}
          </p>
        ) : null}

        <FileDropZone
          accept={{
            'text/vtt': ['.vtt'],
            'application/x-subrip': ['.srt'],
            'text/plain': ['.srt', '.vtt'],
          }}
          hint="Import existing .srt or .vtt subtitle tracks"
          label="Import subtitles (SRT / WebVTT)"
          maxSize={2_000_000}
          onFiles={async ([file]) => {
            if (!file) return
            const text = await file.text()
            const parsed = parseSubtitles(text)
            if (parsed.length === 0) {
              toast.error('No valid subtitle cues found in that file.')
              return
            }
            onCaptionsChange(parsed)
            toast.success(`Imported ${parsed.length} caption cues from ${file.name}.`)
          }}
        />

        {/* Burned-in styling controls */}
        <div className="grid gap-3 rounded-md border border-border/80 bg-muted/20 p-3">
          <div className="flex items-center gap-2">
            <Checkbox
              checked={burnInCaptions}
              id="video-burn-in-captions"
              onCheckedChange={(checked) => onBurnInCaptionsChange(checked === true)}
            />
            <Label htmlFor="video-burn-in-captions">
              Burn styled captions into rendered videos (recommended for Instagram, TikTok, X,
              Threads, Pinterest)
            </Label>
          </div>
          {burnInCaptions ? (
            <div className="grid gap-3 sm:grid-cols-3">
              <div className="grid gap-1.5">
                <Label htmlFor="cap-font-size">
                  Text size ({Math.round(captionStyle.fontSize * 1000) / 10}%)
                </Label>
                <Slider
                  id="cap-font-size"
                  max={7}
                  min={2}
                  onValueChange={([v]) =>
                    onCaptionStyleChange({ ...captionStyle, fontSize: (v ?? 3.2) / 100 })
                  }
                  step={0.2}
                  value={[captionStyle.fontSize * 100]}
                />
              </div>
              <div className="grid gap-1.5">
                <Label htmlFor="cap-pos-y">Vertical position ({Math.round(captionStyle.y)}%)</Label>
                <Slider
                  id="cap-pos-y"
                  max={92}
                  min={15}
                  onValueChange={([v]) => onCaptionStyleChange({ ...captionStyle, y: v ?? 86 })}
                  step={1}
                  value={[captionStyle.y]}
                />
              </div>
              <div className="grid gap-1.5">
                <Label>Style preset</Label>
                <Select
                  onValueChange={(preset) => {
                    if (preset === 'dark-pill') {
                      onCaptionStyleChange({
                        ...captionStyle,
                        background: 'rgba(0,0,0,0.72)',
                        color: '#ffffff',
                        fontWeight: 'bold',
                      })
                    } else if (preset === 'high-contrast') {
                      onCaptionStyleChange({
                        ...captionStyle,
                        background: '#111827',
                        color: '#fde047',
                        fontWeight: 'bold',
                      })
                    } else {
                      onCaptionStyleChange({
                        ...captionStyle,
                        background: 'rgba(255,255,255,0.9)',
                        color: '#0f172a',
                        fontWeight: 'bold',
                      })
                    }
                  }}
                  value={
                    captionStyle.background === '#111827'
                      ? 'high-contrast'
                      : captionStyle.background === 'rgba(255,255,255,0.9)'
                        ? 'light-card'
                        : 'dark-pill'
                  }
                >
                  <SelectTrigger aria-label="Caption look preset">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="dark-pill">Dark translucent pill</SelectItem>
                    <SelectItem value="high-contrast">High-contrast yellow</SelectItem>
                    <SelectItem value="light-card">Light crisp pill</SelectItem>
                  </SelectContent>
                </Select>
              </div>
            </div>
          ) : null}
        </div>

        {/* Editable cue list */}
        {captions.length > 0 ? (
          <div className="grid max-h-64 gap-2 overflow-y-auto pr-1">
            {captions.map((cue, index) => (
              <div
                className="grid gap-2 rounded border border-border bg-background p-2 sm:grid-cols-[90px_90px_1fr_auto]"
                key={cue.id}
              >
                <Input
                  aria-label={`Cue ${index + 1} start seconds`}
                  min={0}
                  onChange={(e) => {
                    const sec = Number(e.target.value)
                    if (!Number.isFinite(sec) || sec < 0) return
                    const startMs = Math.round(sec * 1000)
                    const next = [...captions]
                    next[index] = { ...cue, start: startMs, end: Math.max(cue.end, startMs + 200) }
                    onCaptionsChange(next)
                  }}
                  step="0.1"
                  type="number"
                  value={(cue.start / 1000).toFixed(1)}
                />
                <Input
                  aria-label={`Cue ${index + 1} end seconds`}
                  min={0.1}
                  onChange={(e) => {
                    const sec = Number(e.target.value)
                    if (!Number.isFinite(sec) || sec <= 0) return
                    const next = [...captions]
                    next[index] = { ...cue, end: Math.max(cue.start + 100, Math.round(sec * 1000)) }
                    onCaptionsChange(next)
                  }}
                  step="0.1"
                  type="number"
                  value={(cue.end / 1000).toFixed(1)}
                />
                <Textarea
                  aria-label={`Cue ${index + 1} text`}
                  className="min-h-9 py-1.5 text-xs"
                  maxLength={300}
                  onChange={(e) => {
                    const next = [...captions]
                    next[index] = { ...cue, text: e.target.value }
                    onCaptionsChange(next)
                  }}
                  rows={1}
                  value={cue.text}
                />
                <Button
                  onClick={() => onCaptionsChange(captions.filter((c) => c.id !== cue.id))}
                  size="sm"
                  variant="ghost"
                >
                  Remove
                </Button>
              </div>
            ))}
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">
            No caption cues yet. Click Auto-transcribe audio, import an SRT/VTT file, or add cues
            manually.
          </p>
        )}

        {/* Reviewable subtitle translation retaining source transcript */}
        <div className="grid gap-2 border-t border-border pt-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-medium text-foreground">
              Reviewable Subtitle Translation (source transcript always preserved)
            </span>
            <div className="flex items-center gap-2">
              <Select onValueChange={setTargetLang} value={targetLang}>
                <SelectTrigger aria-label="Target subtitle language" className="h-8 w-40 text-xs">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {TRANSLATION_LANGUAGES.map((lang) => (
                    <SelectItem key={lang.code} value={lang.code}>
                      {lang.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Button
                disabled={captions.length === 0 || translating}
                onClick={() => void handleTranslate()}
                size="sm"
                variant="outline"
              >
                {translating ? 'Translating…' : 'Translate for review'}
              </Button>
            </div>
          </div>

          {translations.length > 0 ? (
            <div className="grid gap-2">
              <div className="flex flex-wrap gap-1.5">
                {translations.map((tr) => (
                  <Button
                    key={tr.language}
                    onClick={() => setActiveTranslationLang(tr.language)}
                    size="sm"
                    variant={activeTranslationLang === tr.language ? 'default' : 'outline'}
                  >
                    {tr.label} · {tr.reviewed ? 'Reviewed' : 'Needs review'}
                  </Button>
                ))}
              </div>
              {activeTranslation ? (
                <div className="grid gap-2 rounded border border-border bg-muted/20 p-2.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <Checkbox
                        checked={activeTranslation.reviewed}
                        id={`review-tr-${activeTranslation.language}`}
                        onCheckedChange={(checked) => {
                          onTranslationsChange(
                            translations.map((t) =>
                              t.language === activeTranslation.language
                                ? { ...t, reviewed: checked === true }
                                : t
                            )
                          )
                        }}
                      />
                      <Label htmlFor={`review-tr-${activeTranslation.language}`}>
                        Mark {activeTranslation.label} translation reviewed
                      </Label>
                    </div>
                    <div className="flex gap-1.5">
                      <Button
                        onClick={() =>
                          downloadBlob(
                            new Blob([formatVtt(activeTranslation.items)], { type: 'text/vtt' }),
                            `captions-${activeTranslation.language}.vtt`
                          )
                        }
                        size="sm"
                        variant="outline"
                      >
                        Export VTT
                      </Button>
                      <Button
                        onClick={() =>
                          downloadBlob(
                            new Blob([formatSrt(activeTranslation.items)], {
                              type: 'application/x-subrip',
                            }),
                            `captions-${activeTranslation.language}.srt`
                          )
                        }
                        size="sm"
                        variant="outline"
                      >
                        Export SRT
                      </Button>
                    </div>
                  </div>
                  <div className="grid max-h-40 gap-1.5 overflow-y-auto">
                    {activeTranslation.items.map((cue, idx) => (
                      <div className="grid gap-1 text-xs sm:grid-cols-2" key={cue.id}>
                        <div className="rounded bg-muted/40 px-2 py-1 text-muted-foreground">
                          <span className="font-mono text-[10px]">
                            {formatSubtitleTimestamp(cue.start, 'vtt')}
                          </span>{' '}
                          {captions[idx]?.text ?? ''}
                        </div>
                        <Input
                          aria-label={`Translated cue ${idx + 1}`}
                          className="h-7 text-xs"
                          onChange={(e) => {
                            const updatedItems = [...activeTranslation.items]
                            updatedItems[idx] = { ...cue, text: e.target.value }
                            onTranslationsChange(
                              translations.map((t) =>
                                t.language === activeTranslation.language
                                  ? { ...t, items: updatedItems }
                                  : t
                              )
                            )
                          }}
                          value={cue.text}
                        />
                      </div>
                    ))}
                  </div>
                </div>
              ) : null}
            </div>
          ) : null}
        </div>
      </div>

      {/* Section 2: Multi-Clip Repurposing & Suggested Highlights */}
      <div className="grid gap-4 rounded-xl border border-border/70 bg-card/70 p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-semibold text-foreground">
              Short Clips &amp; Suggested Highlights
            </h3>
            <p className="text-xs text-muted-foreground">
              Extract multiple short clips from one longer recording with editable in/out timestamps
              preserving complete product claims.
            </p>
          </div>
          <div className="flex flex-wrap gap-2">
            <Button
              disabled={captions.length === 0 || suggesting}
              onClick={() => void handleSuggestHighlights()}
              size="sm"
              variant="secondary"
            >
              {suggesting ? 'Finding highlights…' : 'Suggest highlights from transcript'}
            </Button>
            <Button onClick={addManualClip} size="sm" variant="outline">
              + Add manual clip
            </Button>
          </div>
        </div>

        {clips.length > 0 ? (
          <div className="grid gap-2">
            {clips.map((clip, idx) => (
              <div className="grid gap-2 rounded-md border border-border bg-card p-3" key={clip.id}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Checkbox
                      checked={clip.selected}
                      id={`clip-sel-${clip.id}`}
                      onCheckedChange={(checked) => {
                        const next = [...clips]
                        next[idx] = { ...clip, selected: checked === true }
                        onClipsChange(next)
                      }}
                    />
                    <Input
                      aria-label={`Clip ${idx + 1} title`}
                      className="h-8 w-56 text-xs font-medium"
                      onChange={(e) => {
                        const next = [...clips]
                        next[idx] = { ...clip, title: e.target.value }
                        onClipsChange(next)
                      }}
                      value={clip.title}
                    />
                    <Badge variant="outline">
                      {((clip.endMs - clip.startMs) / 1000).toFixed(1)}s
                    </Badge>
                  </div>
                  <div className="flex items-center gap-1.5">
                    <Button
                      onClick={() =>
                        onApplyClipToSegments([
                          {
                            id: clip.id,
                            label: clip.title,
                            startMs: clip.startMs,
                            endMs: clip.endMs,
                          },
                        ])
                      }
                      size="sm"
                      variant="outline"
                    >
                      Preview in timeline
                    </Button>
                    <Button
                      onClick={() => onClipsChange(clips.filter((c) => c.id !== clip.id))}
                      size="sm"
                      variant="ghost"
                    >
                      Remove
                    </Button>
                  </div>
                </div>
                <div className="grid gap-2 sm:grid-cols-2">
                  <div className="grid gap-1">
                    <Label className="text-xs" htmlFor={`clip-start-${clip.id}`}>
                      In point (seconds)
                    </Label>
                    <Input
                      id={`clip-start-${clip.id}`}
                      min={0}
                      onChange={(e) => {
                        const v = Number(e.target.value)
                        if (!Number.isFinite(v) || v < 0) return
                        const startMs = Math.round(v * 1000)
                        const next = [...clips]
                        next[idx] = {
                          ...clip,
                          startMs,
                          endMs: Math.max(clip.endMs, startMs + 500),
                        }
                        onClipsChange(next)
                      }}
                      step="0.5"
                      type="number"
                      value={(clip.startMs / 1000).toFixed(1)}
                    />
                  </div>
                  <div className="grid gap-1">
                    <Label className="text-xs" htmlFor={`clip-end-${clip.id}`}>
                      Out point (seconds)
                    </Label>
                    <Input
                      id={`clip-end-${clip.id}`}
                      min={0.5}
                      onChange={(e) => {
                        const v = Number(e.target.value)
                        if (!Number.isFinite(v) || v <= 0) return
                        const next = [...clips]
                        next[idx] = {
                          ...clip,
                          endMs: Math.max(clip.startMs + 500, Math.round(v * 1000)),
                        }
                        onClipsChange(next)
                      }}
                      step="0.5"
                      type="number"
                      value={(clip.endMs / 1000).toFixed(1)}
                    />
                  </div>
                </div>
                {clip.preservedClaim ? (
                  <p className="text-xs text-muted-foreground">
                    <span className="font-medium text-foreground">Claim preserved:</span>{' '}
                    {clip.preservedClaim}
                    {clip.rationale ? ` — ${clip.rationale}` : ''}
                  </p>
                ) : null}
              </div>
            ))}
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">
            Leave empty to export the full (or trimmed) video, or add multiple short clips to
            batch-generate repurposing cuts.
          </p>
        )}
      </div>
    </div>
  )
}
