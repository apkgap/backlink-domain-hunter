/**
 * Quick-action URL builders for domain hunters (docs/05 §3.3).
 * Opened in the EXTERNAL browser via the bridge (Wails BrowserOpenURL).
 */

/** Wayback Machine history for a root domain. */
export function waybackUrl(rootDomain: string): string {
  return `https://web.archive.org/web/*/${rootDomain}`;
}

/** Ahrefs free backlink checker (domain is copied to clipboard alongside). */
export function ahrefsCheckerUrl(): string {
  return "https://ahrefs.com/backlink-checker";
}

/** Registrar check: THNIC for .th family, Namecheap otherwise. */
export function registrarUrl(rootDomain: string): string {
  if (rootDomain.endsWith(".th")) {
    return "https://www.thnic.co.th/whois/";
  }
  return `https://www.namecheap.com/domains/registration/results/?domain=${encodeURIComponent(rootDomain)}`;
}