'use strict'

const { execFile } = require('node:child_process')
const { promisify } = require('node:util')
const vscode = require('vscode')
const { codeProjectRequest, createCodeProject, createDraft, draftFromTextRequest } = require('./lib/request')

const execFileAsync = promisify(execFile)
const KEY = 'shots.apiKey'

/** Ask for a workspace API key and keep it in the editor's secret storage. */
async function askForKey(context) {
  const key = await vscode.window.showInputBox({
    title: 'Shots API key',
    prompt: 'A workspace API key with asset:write and/or draft:write scope (Workspace settings › API keys).',
    password: true,
    ignoreFocusOut: true,
  })
  if (key?.trim()) await context.secrets.store(KEY, key.trim())
  return key?.trim()
}

/** @param {vscode.ExtensionContext} context */
function activate(context) {
  context.subscriptions.push(
    vscode.commands.registerCommand('shots.setApiKey', () => askForKey(context)),
    vscode.commands.registerCommand('shots.sendSelection', async () => {
      const editor = vscode.window.activeTextEditor
      if (!editor) return vscode.window.showWarningMessage('Open a file to send code to Shots.')
      const selection = editor.selection
      const whole = selection.isEmpty
      const range = whole ? new vscode.Range(0, 0, editor.document.lineCount, 0) : selection
      const settings = vscode.workspace.getConfiguration('shots')
      try {
        const body = codeProjectRequest({
          fileName: editor.document.fileName,
          languageId: editor.document.languageId,
          text: editor.document.getText(range),
          startLine: whole ? 1 : selection.start.line + 1,
          endLine: whole ? editor.document.lineCount : selection.end.line + 1,
          theme: settings.get('theme') || undefined,
        })
        const key = (await context.secrets.get(KEY)) ?? (await askForKey(context))
        if (!key) return
        const project = await vscode.window.withProgress(
          { location: vscode.ProgressLocation.Notification, title: 'Sending to Shots…' },
          () => createCodeProject(settings.get('origin'), key, body)
        )
        await vscode.env.openExternal(vscode.Uri.parse(project.url))
      } catch (error) {
        vscode.window.showErrorMessage(error instanceof Error ? error.message : String(error))
      }
    }),
    vscode.commands.registerCommand('shots.draftFromSelection', async () => {
      const editor = vscode.window.activeTextEditor
      if (!editor) return vscode.window.showWarningMessage('Open a file to draft a post from selection.')
      const selection = editor.selection
      const range = selection.isEmpty ? new vscode.Range(0, 0, editor.document.lineCount, 0) : selection
      const settings = vscode.workspace.getConfiguration('shots')
      try {
        const base = editor.document.fileName.split(/[\\/]/).pop() || 'snippet'
        const text = `Shipped update from ${base}:\n\n${editor.document.getText(range).slice(0, 2000)}`
        const body = draftFromTextRequest({ title: `Update from ${base}`, text })
        const key = (await context.secrets.get(KEY)) ?? (await askForKey(context))
        if (!key) return
        const draft = await vscode.window.withProgress(
          { location: vscode.ProgressLocation.Notification, title: 'Creating Shots draft…' },
          () => createDraft(settings.get('origin'), key, body)
        )
        await vscode.env.openExternal(vscode.Uri.parse(draft.url))
      } catch (error) {
        vscode.window.showErrorMessage(error instanceof Error ? error.message : String(error))
      }
    }),
    vscode.commands.registerCommand('shots.draftFromGitDiff', async () => {
      const folder = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath
      if (!folder) return vscode.window.showWarningMessage('Open a git workspace folder first.')
      const settings = vscode.workspace.getConfiguration('shots')
      try {
        const [statRes, logRes] = await Promise.all([
          execFileAsync('git', ['diff', '--stat', 'HEAD'], { cwd: folder, maxBuffer: 256 * 1024 }).catch(() => ({ stdout: '' })),
          execFileAsync('git', ['log', '-n', '3', '--pretty=format:- %s'], { cwd: folder, maxBuffer: 64 * 1024 }).catch(() => ({ stdout: '' })),
        ])
        const parts = []
        if (logRes.stdout.trim()) parts.push(`Recent shipped changes:\n${logRes.stdout.trim()}`)
        if (statRes.stdout.trim()) parts.push(`Diff summary:\n${statRes.stdout.trim().slice(0, 1200)}`)
        if (parts.length === 0) return vscode.window.showWarningMessage('No git diff or commits found.')
        const body = draftFromTextRequest({ title: 'Shipped git update', text: parts.join('\n\n') })
        const key = (await context.secrets.get(KEY)) ?? (await askForKey(context))
        if (!key) return
        const draft = await vscode.window.withProgress(
          { location: vscode.ProgressLocation.Notification, title: 'Creating Shots draft from git diff…' },
          () => createDraft(settings.get('origin'), key, body)
        )
        await vscode.env.openExternal(vscode.Uri.parse(draft.url))
      } catch (error) {
        vscode.window.showErrorMessage(error instanceof Error ? error.message : String(error))
      }
    })
  )
}

function deactivate() {}

module.exports = { activate, deactivate }
