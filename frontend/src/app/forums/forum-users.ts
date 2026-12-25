import type {Topic} from '@grpc/spec.pb';

import {computed, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {AuthService} from '@services/auth-service';
import {UserService} from '@services/user';

export function forumUsers(topics: () => (Topic | undefined)[]) {
  const users = inject(UserService);
  const auth = inject(AuthService);
  const ids = computed(() =>
    [
      ...new Set(
        topics()
          .flatMap((topic) => [topic?.userId, topic?.lastMessage?.authorId])
          .filter((id): id is string => !!id && id !== '0'),
      ),
    ].join(','),
  );
  const profiles = rxResource({
    params: () => (ids() ? {ids: ids(), account: auth.account(), roles: auth.roles()} : undefined),
    stream: ({params}) => users.getUserMap$(params.ids.split(',')),
  });
  return computed(() => (profiles.hasValue() ? profiles.value() : undefined));
}
