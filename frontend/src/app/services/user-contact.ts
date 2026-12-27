import {UserContactPlatform} from '@grpc/spec.pb';

/**
 * Client-side mirror of the server's usercontacts.Platforms registry. Used for instant feedback
 * in the profile editor and to render the public icon row. The Go parser stays authoritative on
 * save.
 */
export interface SocialPlatform {
  bareRe: RegExp;
  bareTransform?: (handle: string) => string;
  /** a bootstrap-icons class, or a custom mask icon under src/assets/social/svg/<icon>.svg */
  bi?: string;
  hosts: string[];
  id: UserContactPlatform;
  keepCase?: boolean;
  name: string;
  pathRes: RegExp[];
  reserved?: Set<string>;
  stripAt?: boolean;
  svg?: string;
  /** %s is the stored handle */
  urlTemplate: string;
}

const P = UserContactPlatform;

export const SOCIAL_PLATFORMS: readonly SocialPlatform[] = [
  {
    id: P.USER_CONTACT_PLATFORM_DRIVE2,
    name: 'drive2.ru',
    svg: 'drive2',
    urlTemplate: 'https://www.drive2.ru/users/%s/',
    hosts: ['drive2.ru'],
    bareRe: /^[A-Z0-9][\w-]{0,29}$/i,
    pathRes: [/^\/users\/([A-Za-z0-9][\w-]{0,29})\/?$/],
  },
  {
    id: P.USER_CONTACT_PLATFORM_DZEN,
    name: 'Дзен',
    svg: 'dzen',
    urlTemplate: 'https://dzen.ru/%s',
    hosts: ['dzen.ru', 'zen.yandex.ru'],
    bareRe: /^(?:id\/[0-9a-f]{20,40}|[\w.-]{2,50})$/,
    pathRes: [/^\/(id\/[0-9a-f]{20,40})\/?$/, /^\/([\w.-]{2,50})\/?$/],
  },
  {
    id: P.USER_CONTACT_PLATFORM_YOUTUBE,
    name: 'YouTube',
    bi: 'bi-youtube',
    urlTemplate: 'https://www.youtube.com/%s',
    hosts: ['youtube.com'],
    bareRe: /^(@[\w.-]{3,30}|channel\/UC[\w-]{22}|(?:c|user)\/[\w.-]{1,60})$/,
    pathRes: [
      /^\/(@[\w.-]{3,30})\/?$/,
      /^\/(channel\/UC[\w-]{22})\/?$/,
      /^\/(c\/[\w.-]{1,60})\/?$/,
      /^\/(user\/[\w.-]{1,60})\/?$/,
    ],
    keepCase: true,
    bareTransform: (h) => (h.startsWith('UC') ? 'channel/' + h : h),
  },
  {
    id: P.USER_CONTACT_PLATFORM_TELEGRAM,
    name: 'Telegram',
    bi: 'bi-telegram',
    urlTemplate: 'https://t.me/%s',
    hosts: ['t.me', 'telegram.me', 'telegram.dog'],
    bareRe: /^[A-Z]\w{3,31}$/i,
    pathRes: [/^\/([A-Z]\w{3,31})\/?$/i],
    stripAt: true,
  },
  {
    id: P.USER_CONTACT_PLATFORM_X,
    name: 'X',
    bi: 'bi-twitter-x',
    urlTemplate: 'https://x.com/%s',
    hosts: ['x.com', 'twitter.com'],
    bareRe: /^\w{1,15}$/,
    pathRes: [/^\/(\w{1,15})(?:\/.*)?$/],
    stripAt: true,
    reserved: new Set([
      'about',
      'explore',
      'hashtag',
      'home',
      'i',
      'intent',
      'login',
      'messages',
      'notifications',
      'privacy',
      'search',
      'settings',
      'share',
      'tos',
    ]),
  },
  {
    id: P.USER_CONTACT_PLATFORM_TIKTOK,
    name: 'TikTok',
    bi: 'bi-tiktok',
    urlTemplate: 'https://www.tiktok.com/@%s',
    hosts: ['tiktok.com'],
    bareRe: /^[\w.]{2,24}$/,
    pathRes: [/^\/@([\w.]{2,24})\/?$/],
    stripAt: true,
  },
  {
    id: P.USER_CONTACT_PLATFORM_REDDIT,
    name: 'Reddit',
    bi: 'bi-reddit',
    urlTemplate: 'https://www.reddit.com/user/%s/',
    hosts: ['reddit.com'],
    bareRe: /^[\w-]{3,20}$/,
    pathRes: [/^\/(?:user|u)\/([\w-]{3,20})\/?$/],
    stripAt: true,
  },
  {
    id: P.USER_CONTACT_PLATFORM_FLICKR,
    name: 'Flickr',
    svg: 'flickr',
    urlTemplate: 'https://www.flickr.com/photos/%s/',
    hosts: ['flickr.com'],
    bareRe: /^[\w@-]{2,50}$/,
    pathRes: [/^\/(?:photos|people)\/([\w@-]{2,50})\/?$/],
    keepCase: true,
  },
  {
    id: P.USER_CONTACT_PLATFORM_500PX,
    name: '500px',
    svg: '500px',
    urlTemplate: 'https://500px.com/p/%s',
    hosts: ['500px.com'],
    bareRe: /^[\w-]{1,40}$/,
    pathRes: [/^\/(?:p\/)?([\w-]{1,40})\/?$/],
  },
  {
    id: P.USER_CONTACT_PLATFORM_BEHANCE,
    name: 'Behance',
    bi: 'bi-behance',
    urlTemplate: 'https://www.behance.net/%s',
    hosts: ['behance.net'],
    bareRe: /^[\w-]{1,40}$/,
    pathRes: [/^\/([\w-]{1,40})\/?$/],
  },
  {
    id: P.USER_CONTACT_PLATFORM_VSCO,
    name: 'VSCO',
    svg: 'vsco',
    urlTemplate: 'https://vsco.co/%s',
    hosts: ['vsco.co'],
    bareRe: /^[\w-]{1,40}$/,
    pathRes: [/^\/([\w-]{1,40})(?:\/.*)?$/],
  },
  {
    id: P.USER_CONTACT_PLATFORM_ARTSTATION,
    name: 'ArtStation',
    svg: 'artstation',
    urlTemplate: 'https://www.artstation.com/%s',
    hosts: ['artstation.com'],
    bareRe: /^[\w-]{1,40}$/,
    pathRes: [/^\/([\w-]{1,40})\/?$/],
  },
  {
    id: P.USER_CONTACT_PLATFORM_DEVIANTART,
    name: 'DeviantArt',
    svg: 'deviantart',
    urlTemplate: 'https://www.deviantart.com/%s',
    hosts: ['deviantart.com'],
    bareRe: /^[\w-]{2,40}$/,
    pathRes: [/^\/([\w-]{2,40})(?:\/.*)?$/],
  },
  {
    id: P.USER_CONTACT_PLATFORM_LINKEDIN,
    name: 'LinkedIn',
    bi: 'bi-linkedin',
    urlTemplate: 'https://www.linkedin.com/in/%s/',
    hosts: ['linkedin.com'],
    bareRe: /^[A-Z0-9-]{3,100}$/i,
    pathRes: [/^\/in\/([A-Za-z0-9-]{3,100})\/?$/],
  },
  {
    id: P.USER_CONTACT_PLATFORM_GITHUB,
    name: 'GitHub',
    bi: 'bi-github',
    urlTemplate: 'https://github.com/%s',
    hosts: ['github.com'],
    bareRe: /^[A-Z0-9][A-Z0-9-]{0,38}$/i,
    pathRes: [/^\/([A-Z0-9][A-Z0-9-]{0,38})\/?$/i],
    reserved: new Set([
      'about',
      'collections',
      'contact',
      'enterprise',
      'explore',
      'features',
      'join',
      'login',
      'marketplace',
      'new',
      'notifications',
      'orgs',
      'pricing',
      'security',
      'settings',
      'sponsors',
      'team',
      'topics',
      'trending',
    ]),
  },
  {
    id: P.USER_CONTACT_PLATFORM_VK,
    name: 'VK',
    svg: 'vk',
    urlTemplate: 'https://vk.com/%s',
    hosts: ['vk.com', 'vk.ru'],
    bareRe: /^(id\d+|[\w.]{2,32})$/,
    pathRes: [/^\/(id\d+|[\w.]{2,32})\/?$/],
  },
];

const BY_ID = new Map<UserContactPlatform, SocialPlatform>(SOCIAL_PLATFORMS.map((p) => [p.id, p]));

export function socialPlatform(name: string): SocialPlatform | undefined {
  return SOCIAL_PLATFORMS.find(({id}) => UserContactPlatform[id] === name);
}

export function socialContactUrl(id: UserContactPlatform, username: string): string {
  const platform = BY_ID.get(id);
  return platform ? platform.urlTemplate.replace('%s', username) : '';
}

const HOST_PREFIXES = ['www.', 'm.', 'mobile.', 'old.', 'np.', 'de.', 'uk.', 'fr.'];
const HOST_HEAD = /^[A-Z0-9.-]+\.[A-Z]{2,}(?:[/?#]|$)/i;

function asUrl(raw: string): null | URL {
  let candidate = raw;
  if (!candidate.includes('://')) {
    if (candidate.startsWith('//')) {
      candidate = 'https:' + candidate;
    } else if (candidate.startsWith('www.') || HOST_HEAD.test(candidate)) {
      candidate = 'https://' + candidate;
    } else {
      return null;
    }
  }
  try {
    const url = new URL(candidate);
    return url.hostname ? url : null;
  } catch {
    return null;
  }
}

function stripHostPrefix(host: string): string {
  for (const prefix of HOST_PREFIXES) {
    if (host.startsWith(prefix)) {
      return host.slice(prefix.length);
    }
  }
  return host;
}

export type ParseContactResult = {error: 'bad-format' | 'not-a-profile' | 'wrong-platform'} | {username: string};

function extractFromUrl(platform: SocialPlatform, url: URL): ParseContactResult {
  const host = stripHostPrefix(url.hostname.toLowerCase());
  if (!platform.hosts.includes(host)) {
    return {error: 'wrong-platform'};
  }
  const match = platform.pathRes.map((re) => re.exec(url.pathname)).find((m) => m !== null);

  return match?.[1] ? {username: match[1]} : {error: 'not-a-profile'};
}

function extractFromHandle(platform: SocialPlatform, trimmed: string): ParseContactResult {
  let handle = trimmed;
  if (platform.stripAt && handle.startsWith('@')) {
    handle = handle.slice(1);
  }
  if (platform.bareTransform) {
    handle = platform.bareTransform(handle);
  }

  return platform.bareRe.test(handle) ? {username: handle} : {error: 'bad-format'};
}

/** Mirror of usercontacts.Parse for one platform. */
export function parseContact(id: UserContactPlatform, raw: string): ParseContactResult {
  const platform = BY_ID.get(id);
  if (!platform) {
    return {error: 'bad-format'};
  }

  const trimmed = raw.trim();
  if (!trimmed) {
    return {username: ''};
  }

  // Only treat the input as a URL when it carries a path (or scheme) — a "/". A bare handle
  // never does, and some handles (VK/TikTok/Dzen "first.last") otherwise look like a bare
  // hostname to asUrl and get rejected as a foreign host.
  const url = trimmed.includes('/') ? asUrl(trimmed) : null;
  const extracted = url ? extractFromUrl(platform, url) : extractFromHandle(platform, trimmed);
  return normalize(platform, extracted);
}

function normalize(platform: SocialPlatform, extracted: ParseContactResult): ParseContactResult {
  if ('error' in extracted) {
    return extracted;
  }

  let {username} = extracted;
  if (username === '.' || username === '..' || platform.reserved?.has(username.toLowerCase())) {
    return {error: 'not-a-profile'};
  }
  if (!platform.keepCase) {
    username = username.toLowerCase();
  }

  return username.length > 64 ? {error: 'bad-format'} : {username};
}

/** URL-only platform detection for the "just paste a link" flow. */
export function detectContact(raw: string): null | {platform: UserContactPlatform; username: string} {
  const url = asUrl(raw.trim());
  if (!url || url.pathname === '/') return null;
  const host = stripHostPrefix(url.hostname);
  const platform = SOCIAL_PLATFORMS.find((entry) => entry.hosts.includes(host));
  if (!platform) return null;
  const result = normalize(platform, extractFromUrl(platform, url));
  return 'username' in result ? {platform: platform.id, username: result.username} : null;
}
