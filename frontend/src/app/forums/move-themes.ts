import type {Theme} from '@grpc/spec.pb';

import {inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {ListThemesRequest} from '@grpc/spec.pb';
import {ForumsClient} from '@grpc/spec.pbsc';
import {getForumsThemeTranslation} from '@utils/translations';
import {map} from 'rxjs';

interface Destination {
  label: string;
  theme: Theme;
}

function destinations(themes: Theme[], prefix = ''): Destination[] {
  return themes.flatMap((theme) => {
    const label = prefix + getForumsThemeTranslation(theme.name);
    return [{theme, label}, ...destinations(theme.subthemes ?? [], label + ' / ')];
  });
}

export function moveThemes(enabled: () => boolean) {
  const client = inject(ForumsClient);
  return rxResource({
    params: () => (enabled() ? true : undefined),
    stream: () =>
      client
        .listThemes(new ListThemesRequest({recursive: true}))
        .pipe(map((response) => destinations(response.items ?? []))),
  });
}

export function forumId(value: null | string): string | undefined {
  return value && /^[1-9]\d{0,18}$/.test(value) && BigInt(value) <= 9223372036854775807n ? value : undefined;
}
