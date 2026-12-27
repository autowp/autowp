import type {
  AccountsResponse,
  ContactItems,
  User,
  UserFields,
  UserPreferencesResponse,
  UsersRequest,
  UsersResponse,
} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';

type Fields = Partial<UserFields.AsProtobufJSON>;
type Search = Partial<Omit<UsersRequest.AsProtobufJSON, 'fields'>> & {fields?: Fields};

@Service()
export class UsersApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3';
  private user(id: string) {
    return this.#base + '/users/' + encodeURIComponent(id);
  }

  me(fields?: Fields) {
    return this.#api.get<User.AsProtobufJSON>('users/me', {fields});
  }
  lookup(query: {fields?: Fields | undefined; identity?: string; userId?: string | undefined}) {
    const {userId, ...params} = query;
    const path = userId ? 'users/' + encodeURIComponent(userId) : 'users/lookup';
    return this.#api.get<User.AsProtobufJSON>(path, params);
  }
  users(params: Search) {
    return this.#api.get<UsersResponse.AsProtobufJSON>('users', params);
  }
  publicUsers(params: Search) {
    return this.#api.getPublic<UsersResponse.AsProtobufJSON>('users', params);
  }
  identities() {
    return this.#api.get<AccountsResponse.AsProtobufJSON>('account/identities');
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
    return this.#http.get<UserPreferencesResponse.AsProtobufJSON>(this.user(id) + '/preferences', {
      transferCache: false,
    });
  }
  notifications(id: string, enabled: boolean) {
    const url = this.user(id) + '/comment-notifications';
    return enabled ? this.#http.put(url, null) : this.#http.delete(url);
  }
  blacklist() {
    return this.#api.get<UsersResponse.AsProtobufJSON>('account/blacklist');
  }
  block(id: string, blocked: boolean) {
    const url = this.#base + '/account/blacklist/' + encodeURIComponent(id);
    return blocked ? this.#http.put(url, null) : this.#http.delete(url);
  }
  contacts() {
    return this.#api.get<ContactItems.AsProtobufJSON>('contacts');
  }
  setContact(id: string, selected: boolean) {
    const url = this.#base + '/contacts';
    return selected ? this.#http.post(url, {contactUserId: id}) : this.#http.delete(url + '/' + encodeURIComponent(id));
  }
  update(id: string, changes: Partial<User.AsProtobufJSON>, contactsRevision?: string) {
    return this.#http.patch(this.user(id), changes, {
      params: contactsRevision === undefined ? {} : {expectedContactsRevision: contactsRevision},
    });
  }
}
