/** Copy a value to the clipboard. Falls back to the legacy execCommand path
 * when the async Clipboard API is unavailable or blocked. */
export async function copyText(value: string): Promise<void> {
  if (!value) return
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value)
      return
    } catch {
      // Fall through to the legacy path.
    }
  }
  const field = document.createElement('textarea')
  field.value = value
  field.setAttribute('readonly', '')
  field.style.position = 'fixed'
  field.style.opacity = '0'
  document.body.appendChild(field)
  field.select()
  document.execCommand('copy')
  document.body.removeChild(field)
}
