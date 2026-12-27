import type {Contact} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {catchError, map, of, throwError} from 'rxjs';

import {isNotFoundError} from '../api-error';
import {JsonApi} from './json-api';

@Service()
export class AppContactsService {
  readonly #api = inject(JsonApi);

  public isInContacts$(userId: string): Observable<boolean> {
    return this.#api.get<Contact.AsProtobufJSON>('contacts/' + encodeURIComponent(userId)).pipe(
      map((response) => !!response.contactUserId),
      catchError((err: unknown) => {
        if (isNotFoundError(err)) {
          return of(false);
        }

        return throwError(() => err);
      }),
    );
  }
}
