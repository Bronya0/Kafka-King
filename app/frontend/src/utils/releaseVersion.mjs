// Stable tags use v?major.minor[.patch]. Legacy prereleases include
// v0.36alpha2 and v0.45.alpha.2 as well as hyphenated tags like v0.41-alpha.
const tagPattern = /^v?(\d+)\.(\d+)(?:\.(\d+))?(-[\da-z-]+(?:\.[\da-z-]+)*|\.?(?:alpha|beta|rc|test)(?:\.?\d+)?)?(?:\+[\da-z-]+(?:\.[\da-z-]+)*)?$/i

function parseTag(tag) {
  const match = typeof tag === 'string' && tag.trim().match(tagPattern)
  if (!match) return null

  const parts = [Number(match[1]), Number(match[2]), Number(match[3] ?? 0)]
  return parts.every(Number.isSafeInteger) ? { parts, prerelease: Boolean(match[4]) } : null
}

export function isNewerStableRelease(installedTag, latestTag) {
  const installed = parseTag(installedTag)
  const latest = parseTag(latestTag)
  if (!installed || !latest || latest.prerelease) return false

  for (let i = 0; i < installed.parts.length; i++) {
    if (latest.parts[i] !== installed.parts[i]) return latest.parts[i] > installed.parts[i]
  }
  return installed.prerelease
}
