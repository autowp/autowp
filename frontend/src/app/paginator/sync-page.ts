import {isPlatformBrowser} from '@angular/common';
import {inject, PLATFORM_ID} from '@angular/core';
import {ActivatedRoute, Router} from '@angular/router';

export function syncPage() {
  const router = inject(Router);
  const route = inject(ActivatedRoute);
  const browser = isPlatformBrowser(inject(PLATFORM_ID));
  return (requested: number, current: number | undefined) => {
    if (browser && current && requested !== current && !router.currentNavigation()) {
      void router.navigate([], {
        relativeTo: route,
        queryParams: {page: current === 1 ? null : current},
        queryParamsHandling: 'merge',
        preserveFragment: true,
        replaceUrl: true,
      });
    }
  };
}
