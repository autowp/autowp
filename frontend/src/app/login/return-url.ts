// Router state is relative to the application base, even on a localized site.
export function loginReturnUrl(base: string, route: string): string {
  const root = new URL('.', base);
  const target = new URL(`.${route}`, root);
  return target.origin === root.origin ? target.href : root.href;
}

export function previousPage(base: string, referrer: string): string {
  const root = new URL('.', base);
  const target = URL.parse(referrer, root);
  if (target?.origin !== root.origin || !target.pathname.startsWith(root.pathname)) return root.href;
  const path = target.pathname.slice(root.pathname.length);
  return /^(?:login|signup)(?:[;/]|$)/u.test(path) ? root.href : target.href;
}
