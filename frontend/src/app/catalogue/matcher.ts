import {UrlSegment} from '@angular/router';

export function cataloguePathMatcher(url: UrlSegment[]) {
  if (url.length <= 0) {
    return null;
  }

  const consumed: UrlSegment[] = [];
  const path: string[] = [];
  let type = 'default';
  for (const segment of url) {
    if (segment.path === 'sport' || segment.path === 'tuning') {
      type = segment.path;
      consumed.push(segment);
      break;
    }
    if (['exact', 'gallery', 'pictures', 'specifications'].includes(segment.path)) {
      break;
    }
    consumed.push(segment);
    path.push(segment.path);
  }

  return {
    consumed,
    posParams: {
      path: new UrlSegment(path.join('/'), {}),
      type: new UrlSegment(type, {}),
    },
  };
}
