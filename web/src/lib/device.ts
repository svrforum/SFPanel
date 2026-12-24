/** What a certificate is installed on, each in its own way. */
export type Device = 'android' | 'ios' | 'windows' | 'mac'

/**
 * The device this page is open on; null for any other. An iPad says it is a
 * Mac, and is told by its touch screen.
 */
export function thisDevice(userAgent: string, touchPoints: number): Device | null {
  if (/Android/i.test(userAgent)) return 'android'
  if (/iPhone|iPad|iPod/i.test(userAgent)) return 'ios'
  if (/Macintosh|Mac OS X/i.test(userAgent)) return touchPoints > 1 ? 'ios' : 'mac'
  if (/Windows/i.test(userAgent)) return 'windows'
  return null
}
