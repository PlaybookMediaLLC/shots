export function changelogUrl(version: string): string | null {
  if (/^\d+\.\d+\.\d+-nightly\.\d+$/.test(version)) {
    return `https://api.github.com/repos/PlaybookMediaLLC/shots/releases/tags/desktop_nightly_v${version}`;
  }
  if (/^\d+\.\d+\.\d+$/.test(version)) {
    return `https://raw.githubusercontent.com/PlaybookMediaLLC/shots/main/founder-hub/packages/changelog/content/desktop/${version}.md`;
  }
  return null;
}
