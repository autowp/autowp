import {computed, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {AuthService} from '@services/auth-service';
import {UserService} from '@services/user';
import {catchError, forkJoin, map, of} from 'rxjs';

export function forumUsers(userIDs: () => (string | undefined)[]) {
  const users = inject(UserService);
  const auth = inject(AuthService);
  const ids = computed(() => [...new Set(userIDs().filter((id): id is string => !!id && id !== '0'))].join(','));
  return rxResource({
    params: () => (ids() ? {ids: ids(), account: auth.account(), roles: auth.roles()} : undefined),
    stream: ({params}) =>
      forkJoin(
        params.ids.split(',').map((id) =>
          users.getUser$(id).pipe(
            map((user) => ({id, user, failed: false})),
            catchError(() => of({id, user: null, failed: true})),
          ),
        ),
      ).pipe(
        map((rows) => ({
          users: new Map(rows.flatMap(({id, user}) => (user ? [[id, user] as const] : []))),
          failed: rows.some(({failed}) => failed),
        })),
      ),
  });
}
