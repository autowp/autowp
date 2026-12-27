import type {User} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject} from '@angular/core';
import {UsersApi} from '@services/users-api';
import {validID} from '@utils/route-param';
import {catchError, debounceTime, map, of, switchMap} from 'rxjs';

import {ToastsService} from '../toasts/toasts.service';

export function createUserTypeahead(byId?: (id: string) => Observable<null | User.AsProtobufJSON>) {
  const client = inject(UsersApi);
  const toast = inject(ToastsService);
  const lookup = byId ?? ((userId: string) => client.lookup({userId}));
  return (text$: Observable<string>) =>
    text$.pipe(
      debounceTime(200),
      switchMap((query) => {
        if (!query || (query.startsWith('#') && !validID(query.slice(1)))) return of([]);
        const search = query.startsWith('#')
          ? lookup(query.slice(1)).pipe(map((user) => (user ? [user] : [])))
          : client.users({limit: 10, search: query, skipPaginator: true}).pipe(map((response) => response.items ?? []));
        return search.pipe(
          catchError((err: unknown) => {
            toast.handleError(err);
            return of([]);
          }),
        );
      }),
    );
}
