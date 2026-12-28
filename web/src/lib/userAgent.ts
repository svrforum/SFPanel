/**
 * What a browser calls itself, as the two words that tell one device from
 * another: "Chrome · Windows", "Safari · iPhone". Every browser claims to be
 * the ones before it, so the order matters. '' for what it does not say.
 */
export function describeUserAgent(ua: string): { browser: string; system: string; phone: boolean } {
  const system = /iPhone/.test(ua) ? 'iPhone'
    : /iPad/.test(ua) ? 'iPad'
    : /Android/.test(ua) ? 'Android'
    : /Windows/.test(ua) ? 'Windows'
    : /Macintosh|Mac OS X/.test(ua) ? 'macOS'
    : /CrOS/.test(ua) ? 'ChromeOS'
    : /Linux/.test(ua) ? 'Linux'
    : ''
  const browser = /; wv\)/.test(ua) ? 'SFPanel'
    : /Whale\//.test(ua) ? 'Whale'
    : /SamsungBrowser\//.test(ua) ? 'Samsung Internet'
    : /Edg(e|A|iOS)?\//.test(ua) ? 'Edge'
    : /OPR\/|OPT\//.test(ua) ? 'Opera'
    : /Firefox\/|FxiOS\//.test(ua) ? 'Firefox'
    : /Chrome\/|CriOS\//.test(ua) ? 'Chrome'
    : /Safari\//.test(ua) ? 'Safari'
    : ''
  return { browser, system, phone: system === 'iPhone' || system === 'Android' }
}
