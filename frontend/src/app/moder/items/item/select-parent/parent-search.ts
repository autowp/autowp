import {DestroyRef, inject} from '@angular/core';
import {takeUntilDestroyed} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router} from '@angular/router';
import {debounceTime, Subject} from 'rxjs';

export function parentSearch() {
  const destroy = inject(DestroyRef);
  const router = inject(Router);
  const route = inject(ActivatedRoute);
  const input = new Subject<null | string>();
  route.queryParamMap.pipe(takeUntilDestroyed(destroy)).subscribe(() => {
    input.next(null);
  });
  input.pipe(debounceTime(300), takeUntilDestroyed(destroy)).subscribe((search) => {
    if (search === null) return;
    void router.navigate([], {
      queryParams: {search: search.trim() || null, page: null, brand_id: null},
      queryParamsHandling: 'merge',
    });
  });
  return (value: string) => {
    input.next(value);
  };
}
