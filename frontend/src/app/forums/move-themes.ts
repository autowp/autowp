import type {Theme} from '@grpc/spec.pb';

import {computed, effect, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {Router} from '@angular/router';
import {ListThemesRequest} from '@grpc/spec.pb';
import {ForumsClient} from '@grpc/spec.pbsc';
import {AuthService, Role} from '@services/auth-service';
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

export function moveSession() {
  const auth = inject(AuthService);
  const router = inject(Router);
  const allowed = auth.hasRole(Role.FORUMS_MODER);
  effect(() => {
    if (allowed() === false) void router.navigate(['/error-403'], {replaceUrl: true});
  });
  return computed(() => (allowed() ? auth.account() : undefined));
}

export function moveThemes(enabled: () => boolean) {
  const client = inject(ForumsClient);
  const auth = inject(AuthService);
  return rxResource({
    params: () => (enabled() ? auth.account() : undefined),
    stream: () =>
      client
        .listThemes(new ListThemesRequest({recursive: true}))
        .pipe(map((response) => destinations(response.items ?? []))),
  });
}

export function forumId(value: null | string): string | undefined {
  return value && /^[1-9]\d{0,18}$/.test(value) && BigInt(value) <= 9223372036854775807n ? value : undefined;
}
