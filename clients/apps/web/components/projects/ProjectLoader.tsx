'use client'

import * as React from 'react'
import { usePathname, useRouter, useSearchParams } from 'next/navigation'
import { registerNavigationGuard } from '@/lib/platform/navigation-guard'
import { platformHref } from '@/lib/platform/navigation'
import { TRPCClientError } from '@trpc/client'
import { toast } from 'sonner'
import { templateStarter } from '@/lib/design/templates'
import { hasCanvasContent } from '@/lib/editor/canvas-content'
import { projectIdSchema } from '@/lib/projects/schema'
import {
  autosaveDesignAsProject,
  clearProjectParam,
  openProject,
  releaseDraft,
  saveProjectNow,
  startNewDesign,
  useProjectSession,
} from '@/lib/projects/session'
import { useTRPCClient } from '@/lib/trpc/react'
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { useCanSaveProjects } from '@/lib/platform/can-start-post'
import { consumePendingEditorImage, setPendingEditorImage } from '@/lib/platform/editor-handoff'
import { useImageStore } from '@/lib/store'

/**
 * Drop `?start=` once handled, so a reload keeps the new work instead of
 * starting again. A null state lets the router see the change, so choosing
 * New → Screenshot again starts again.
 */
function clearStartParam(): void {
  const url = new URL(window.location.href)
  url.searchParams.delete('start')
  url.searchParams.delete('template')
  url.searchParams.delete('handoff')
  window.history.replaceState(null, '', url)
}

/** Long enough that a burst of edits, or a person about to name it themselves, comes first. */
const AUTOSAVE_AFTER_MS = 30_000

/**
 * Opens the project named by `?project=<id>` when the editor mounts, or
 * reopens the project that was open when the editor comes back into view,
 * so the canvas and the project never drift apart. `?start=new` (New →
 * Screenshot) saves and closes that project instead and starts a clean canvas,
 * or the template named by `&template=<id>`.
 * Leaving the editor saves what is pending.
 */
type ProjectLoadState =
  | { kind: 'idle' }
  | { kind: 'loading' }
  | { kind: 'missing'; message: string; reason: 'invalid' | 'not-found' }
  | { kind: 'missing'; message: string; reason: 'error'; requestedId: string }

export function ProjectLoader() {
  const pathname = usePathname()
  const router = useRouter()
  const trpcClient = useTRPCClient()
  const mountedRef = React.useRef(true)
  const loadSeqRef = React.useRef(0)
  const startedRef = React.useRef(false)
  const startingRef = React.useRef(false)
  const confirmStartRef = React.useRef(false)
  const [confirmStart, setConfirmStart] = React.useState(false)
  const [loadState, setLoadState] = React.useState<ProjectLoadState>({ kind: 'idle' })
  const loadStateRef = React.useRef<ProjectLoadState>(loadState)
  const hasLocalContent = useImageStore(
    (state) => hasCanvasContent(state) || state.slides.length > 0
  )
  const searchParams = useSearchParams()
  const start = searchParams.get('start')
  const template = searchParams.get('template')
  const handoff = searchParams.get('handoff')
  const { status, error } = useProjectSession()

  React.useEffect(() => {
    confirmStartRef.current = confirmStart
  }, [confirmStart])

  React.useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      if (confirmStartRef.current) setPendingEditorImage(null)
    }
  }, [])

  React.useEffect(() => {
    loadStateRef.current = loadState
  }, [loadState])

  const loadProjectById = React.useCallback(
    (projectId: string) => {
      const seq = ++loadSeqRef.current
      setLoadState({ kind: 'loading' })
      openProject(trpcClient, projectId)
        .then((outcome) => {
          if (!mountedRef.current || seq !== loadSeqRef.current) return
          setLoadState({ kind: 'idle' })
          if (outcome === 'recovered') {
            toast.success('Recovered your unsaved changes', {
              description: 'They are being saved to the project now.',
            })
          }
        })
        .catch((failure: unknown) => {
          if (!mountedRef.current || seq !== loadSeqRef.current) return
          const missing = failure instanceof TRPCClientError && failure.data?.code === 'NOT_FOUND'
          setLoadState(
            missing
              ? {
                  kind: 'missing',
                  message:
                    'This project may have been deleted, or you may not have access to it in the current workspace.',
                  reason: 'not-found',
                }
              : {
                  kind: 'missing',
                  message: 'Check your connection, then try opening this project again.',
                  reason: 'error',
                  requestedId: projectId,
                }
          )
        })
    },
    [trpcClient]
  )

  React.useEffect(() => {
    if (status === 'error' || status === 'offline' || status === 'conflict') {
      toast.error('Your project has not been saved', {
        id: 'project-save-error',
        description: error ?? 'Open the project menu to resolve the problem.',
        duration: Infinity,
        action:
          status === 'conflict'
            ? undefined
            : {
                label: 'Retry',
                onClick: () => void saveProjectNow(),
              },
      })
    } else if (status === 'saved') {
      toast.dismiss('project-save-error')
    }
  }, [status, error])

  React.useEffect(() => {
    if (startedRef.current) return
    startedRef.current = true
    const params = new URLSearchParams(window.location.search)
    // A new screenshot is started below, and must not reopen the last project first.
    if (params.get('start') === 'new') return
    const requested = params.get('project') ?? useProjectSession.getState().projectId
    if (!requested) {
      releaseDraft()
      return
    }
    const parsed = projectIdSchema.safeParse(requested)
    if (!parsed.success) {
      setLoadState({
        kind: 'missing',
        message: 'This project link is not valid, or the project no longer exists.',
        reason: 'invalid',
      })
      return
    }
    loadProjectById(parsed.data)
  }, [loadProjectById])

  const begin = React.useCallback(
    async (discardLocal: boolean) => {
      if (startingRef.current) return
      startingRef.current = true
      setConfirmStart(false)
      try {
        const design = template ? templateStarter(template) : undefined
        if (template && !design)
          toast.error('That template is no longer available', {
            description: 'A blank screenshot was started instead.',
          })
        const outcome = await startNewDesign(trpcClient, discardLocal, design)
        if (!mountedRef.current) {
          setPendingEditorImage(null)
          return
        }
        if (outcome === 'local-design') {
          setConfirmStart(true)
          return
        }
        clearStartParam()
        if (outcome === 'started' && !template && handoff) {
          const pending = consumePendingEditorImage(handoff)
          if (pending) {
            useImageStore.getState().setImage(pending.file)
          }
        } else {
          setPendingEditorImage(null)
        }
        // The project's own save error stays on screen with its Retry.
        if (outcome === 'not-saved') {
          toast.error('A new screenshot was not started', {
            description: 'Your project is still open because its last changes are not saved.',
          })
        }
      } catch {
        setPendingEditorImage(null)
        if (mountedRef.current) {
          clearStartParam()
          toast.error('Could not start a new screenshot', {
            description: 'Check your connection, then choose New → Screenshot again.',
          })
        }
      } finally {
        startingRef.current = false
      }
    },
    [handoff, template, trpcClient]
  )

  React.useEffect(() => {
    if (start === 'new') void begin(false)
  }, [start, begin])

  // Work belongs to the workspace, not one browser: a design with content becomes a
  // project shortly after the last edit. The browser's copy covers the moments before.
  const canSave = useCanSaveProjects()
  const autosaveBlocked = React.useRef(false)
  const autosave = React.useCallback(async () => {
    if (!canSave || autosaveBlocked.current || loadStateRef.current.kind !== 'idle') return
    try {
      await autosaveDesignAsProject(trpcClient)
    } catch {
      // A plan limit or a lost connection: stop asking, and the browser's copy keeps the work.
      autosaveBlocked.current = true
      toast.info('Saved in this browser only', {
        description: 'Save it as a project to keep it in your workspace.',
        id: 'project-autosave',
      })
    }
  }, [canSave, trpcClient])
  React.useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined
    const stop = useImageStore.subscribe(() => {
      clearTimeout(timer)
      if (!useProjectSession.getState().projectId)
        timer = setTimeout(() => void autosave(), AUTOSAVE_AFTER_MS)
    })
    return () => {
      clearTimeout(timer)
      stop()
    }
  }, [autosave])

  React.useEffect(
    () =>
      registerNavigationGuard(async () => {
        if (!useProjectSession.getState().projectId) {
          await autosave()
          return
        }
        await saveProjectNow()
        if (useProjectSession.getState().status !== 'saved')
          throw new Error('Save the screenshot project before leaving.')
      }, true),
    [autosave]
  )
  React.useEffect(() => () => void saveProjectNow(), [])

  const hasLocalDraft = loadState.kind === 'missing' && hasLocalContent

  const handleStartFreshFromMissing = async () => {
    clearProjectParam()
    setLoadState({ kind: 'idle' })
    releaseDraft()
    try {
      await startNewDesign(trpcClient, true)
    } catch {
      toast.error('Could not start a fresh design', {
        description: 'Reload the page and try again.',
      })
    }
  }

  const handleKeepLocalDraft = () => {
    clearProjectParam()
    setLoadState({ kind: 'idle' })
    releaseDraft()
  }

  const handleBackToProjects = () => {
    if (loadState.kind === 'missing' && loadState.reason !== 'error') {
      clearProjectParam()
      releaseDraft()
    }
    router.push(platformHref(pathname, '/library'))
  }

  return (
    <>
      <AlertDialog open={loadState.kind === 'loading'}>
        <AlertDialogContent aria-busy="true">
          <AlertDialogHeader>
            <AlertDialogTitle>Opening project…</AlertDialogTitle>
            <AlertDialogDescription>
              Loading the requested project from your workspace.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <Button onClick={handleBackToProjects} variant="outline">
              Back to Projects
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={loadState.kind === 'missing'}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {loadState.kind === 'missing' && loadState.reason === 'error'
                ? 'Could not open project'
                : 'Project not found'}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {loadState.kind === 'missing' ? loadState.message : ''}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter className="flex-wrap gap-2">
            <Button onClick={handleBackToProjects} variant="outline">
              Back to Projects
            </Button>
            {loadState.kind === 'missing' && loadState.reason === 'error' ? (
              <Button onClick={() => loadProjectById(loadState.requestedId)} variant="outline">
                Try again
              </Button>
            ) : null}
            {hasLocalDraft ? (
              <Button onClick={handleKeepLocalDraft} variant="outline">
                Keep local draft
              </Button>
            ) : null}
            <Button
              onClick={() => void handleStartFreshFromMissing()}
              variant={hasLocalDraft ? 'destructive' : 'default'}
            >
              Start fresh
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={confirmStart}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Start a new screenshot?</AlertDialogTitle>
            <AlertDialogDescription>
              The design on the canvas is saved only in this browser, not to the workspace. Starting
              a new screenshot replaces it. To keep it, choose Keep editing, then Save as project.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <Button
              onClick={() => {
                setPendingEditorImage(null)
                setConfirmStart(false)
                clearStartParam()
              }}
              variant="outline"
            >
              Keep editing
            </Button>
            <Button onClick={() => void begin(true)} variant="destructive">
              Replace with a new screenshot
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
