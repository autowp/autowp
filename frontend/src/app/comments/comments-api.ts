import type {AddCommentRequest, AddCommentResponse, CommentsVoteCommentResponse} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {CommentsType} from '@grpc/spec.pb';
import {API_ORIGIN} from '@services/api-origin';

@Service()
export class CommentsApi {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3';

  public add(body: AddCommentRequest.AsProtobufJSON) {
    return this.#http.post<AddCommentResponse.AsProtobufJSON>(this.#base + '/comments', body, {transferCache: false});
  }

  public vote(id: string, vote: -1 | 1) {
    return this.#http.put<CommentsVoteCommentResponse.AsProtobufJSON>(
      this.#base + '/comments/' + encodeURIComponent(id) + '/votes/me',
      {vote},
    );
  }

  public move(id: string, type: CommentsType, itemId: string, expectedTopicId: string) {
    return this.#http.put(this.#base + '/comments/' + encodeURIComponent(id) + '/discussion', {
      typeId: CommentsType[type],
      itemId,
      expectedTopicId,
    });
  }

  public markRead(type: CommentsType, itemId: string, throughMessageId: string) {
    return this.#http.put(this.discussion(type, itemId) + '/read-position', {throughMessageId});
  }

  public setSubscription(type: CommentsType, itemId: string, subscribed: boolean) {
    const url = this.discussion(type, itemId) + '/subscription';
    return subscribed ? this.#http.put(url, null) : this.#http.delete(url);
  }

  private discussion(type: CommentsType, itemId: string) {
    return this.#base + '/discussions/' + CommentsType[type] + '/' + encodeURIComponent(itemId);
  }
}
