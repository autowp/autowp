import type {
  AccountsResponse,
  ContactItems,
  UserFields,
  UserPreferencesResponse,
  UsersRequest,
  UsersResponse,
} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {User, UserContactPlatform} from '@grpc/spec.pb';
import {Timestamp} from '@ngx-grpc/well-known-types';
import {map} from 'rxjs';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';

type Fields = Partial<UserFields.AsProtobufJSON>;
type Search = Partial<Omit<UsersRequest.AsProtobufJSON, 'fields'>> & {fields?: Fields};

// Mixed catalogue screens still consume the same User model from embedded gRPC responses.
function profile(value: User.AsProtobufJSON) {
  const {avatar, img, photo, createTime, lastOnline, contacts, ...fields} = value;
  return new User({
    ...fields,
    avatar: avatar ?? undefined,
    img: img ?? undefined,
    photo: photo ?? undefined,
    createTime: createTime ? Timestamp.fromDate(new Date(createTime)) : undefined,
    lastOnline: lastOnline ? Timestamp.fromDate(new Date(lastOnline)) : undefined,
    contacts: (contacts ?? []).map(({platform, username}) => ({
      username,
      platform: Object.hasOwn(UserContactPlatform, platform)
        ? UserContactPlatform[platform as keyof typeof UserContactPlatform]
        : UserContactPlatform.USER_CONTACT_PLATFORM_UNSPECIFIED,
    })),
  });
}

@Service()
export class UsersApi {
  readonly #api = inject(JsonApi);
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3';
  private user(id: string) {
    return this.#base + '/users/' + encodeURIComponent(id);
  }

  me(fields?: Fields) {
    return this.#api.get<User.AsProtobufJSON>('users/me', {fields}).pipe(map(profile));
  }
  lookup(query: {fields?: Fields | undefined; identity?: string; userId?: string | undefined}) {
    const {userId, ...params} = query;
    const path = userId ? 'users/' + encodeURIComponent(userId) : 'users/lookup';
    return this.#api.get<User.AsProtobufJSON>(path, params).pipe(map(profile));
  }
  users(params: Search, authenticated = true) {
    const query = {...params};
    const result = authenticated
      ? this.#api.get<UsersResponse.AsProtobufJSON>('users', query)
      : this.#api.getPublic<UsersResponse.AsProtobufJSON>('users', query);
    return result.pipe(map(({items, paginator}) => ({items: (items ?? []).map(profile), paginator})));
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
