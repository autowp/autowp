import type {
  CreateTopicResponse,
  ForumsUserSummary,
  ListThemesRequest,
  ListThemesResponse,
  ListTopicsRequest,
  ListTopicsResponse,
  Theme,
  Topic,
} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {API_ORIGIN} from '@services/api-origin';

@Service()
export class ForumsApi {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/forums';

  summary() {
    return this.#http.get<ForumsUserSummary.AsProtobufJSON>(this.#base + '/me/summary', {transferCache: false});
  }
  theme(id: string) {
    return this.#http.get<Theme.AsProtobufJSON>(this.#base + '/sections/' + encodeURIComponent(id), {
      transferCache: false,
    });
  }
  topic(id: string) {
    return this.#http.get<Topic.AsProtobufJSON>(this.#base + '/topics/' + encodeURIComponent(id), {
      transferCache: false,
    });
  }
  themes(params: Partial<ListThemesRequest.AsProtobufJSON>) {
    return this.#http.get<ListThemesResponse.AsProtobufJSON>(this.#base + '/sections', {params, transferCache: false});
  }
  topics(params: Partial<ListTopicsRequest.AsProtobufJSON>) {
    return this.#http.get<ListTopicsResponse.AsProtobufJSON>(this.#base + '/topics', {params, transferCache: false});
  }
  createTopic(body: {
    message: string;
    moderatorAttention: boolean;
    requestId: string;
    topic: Pick<Topic.AsProtobufJSON, 'name' | 'subscription' | 'themeId'>;
  }) {
    return this.#http.post<CreateTopicResponse.AsProtobufJSON>(this.#base + '/topics', body);
  }
  updateTopic(topic: Topic.AsProtobufJSON, change: {status: string} | {themeId: string}) {
    return this.#http.patch(this.#base + '/topics/' + encodeURIComponent(topic.id), change, {
      params: {expectedThemeId: topic.themeId, expectedStatus: topic.status},
    });
  }
}
