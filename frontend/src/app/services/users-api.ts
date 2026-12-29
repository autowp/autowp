import type {UserPatchField} from '@grpc/http-types';
import type {
  AccountsResponse,
  ContactItems,
  UpdateUserRequest,
  User,
  UserFields,
  UserPreferencesResponse,
  UsersRequest,
  UsersResponse,
} from '@grpc/models';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {map} from 'rxjs';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';

type UserSearch = Partial<Omit<UsersRequest, 'fields'>> & {fields?: Partial<UserFields>};

function profile(user: User) {
  return {...user, specsWeight: Number(user.specsWeight)};
}

@Service()
export class UsersApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3';
  private user(id: string) {
    return this.#base + '/users/' + encodeURIComponent(id);
  }

  me(fields?: Partial<UserFields>) {
    return this.#api.get<User>('users/me', {fields}).pipe(map(profile));
  }
  lookup(query: {fields?: Partial<UserFields> | undefined; identity?: string; userId?: string | undefined}) {
    const {userId, ...params} = query;
    const path = userId ? 'users/' + encodeURIComponent(userId) : 'users/lookup';
    // ProtoJSON represents non-finite doubles as strings. Profile consumers use a JS number.
    return this.#api.get<User>(path, params).pipe(map(profile));
  }
  users(params: UserSearch) {
    return this.#api.get<UsersResponse>('users', params);
  }
  publicUsers(params: UserSearch) {
    return this.#api.getPublic<UsersResponse>('users', params);
  }
  identities() {
    return this.#api.get<AccountsResponse>('account/identities');
  }
  removeIdentity(id: string) {
    return this.#http.delete(this.#base + '/account/identities/' + encodeURIComponent(id));
  }
  removeUser(id: string) {
    return this.#http.post(this.user(id) + '/deletion', {});
  }
  removePhoto(id: string) {
    return this.#http.delete(this.user(id) + '/avatar');
  }
  preferences(id: string) {
    return this.#http.get<UserPreferencesResponse>(this.user(id) + '/preferences', {
      transferCache: false,
    });
  }
  notifications(id: string, enabled: boolean) {
    const url = this.user(id) + '/comment-notifications';
    return enabled ? this.#http.put(url, null) : this.#http.delete(url);
  }
  blacklist() {
    return this.#api.get<UsersResponse>('account/blacklist');
  }
  block(id: string, blocked: boolean) {
    const url = this.#base + '/account/blacklist/' + encodeURIComponent(id);
    return blocked ? this.#http.put(url, null) : this.#http.delete(url);
  }
  contacts() {
    return this.#api.get<ContactItems>('contacts');
  }
  setContact(id: string, selected: boolean) {
    const url = this.#base + '/contacts';
    return selected ? this.#http.post(url, {contactUserId: id}) : this.#http.delete(url + '/' + encodeURIComponent(id));
  }
  update(
    id: string,
    changes: Partial<Pick<User, UserPatchField>>,
    contactsRevision?: UpdateUserRequest['expectedContactsRevision'],
  ) {
    return this.#http.patch(this.user(id), changes, {
      params: contactsRevision === undefined ? {} : {expectedContactsRevision: contactsRevision},
    });
  }
}
