import {computed, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {AuthService} from '@services/auth-service';
import {UserService} from '@services/user';

export function forumUsers(userIDs: () => (string | undefined)[]) {
  const users = inject(UserService);
  const auth = inject(AuthService);
  const ids = computed(() => [...new Set(userIDs().filter((id): id is string => !!id && id !== '0'))].join(','));
  return rxResource({
    params: () => (ids() ? {ids: ids(), account: auth.account(), roles: auth.roles()} : undefined),
    stream: ({params}) => users.getAuthorProfiles$(params.ids.split(',')),
  });
}
