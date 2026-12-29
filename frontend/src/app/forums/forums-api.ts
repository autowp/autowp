import type {
  CreateTopicResponse,
  ForumsUserSummary,
  ListThemesRequest,
  ListThemesResponse,
  ListTopicsRequest,
  ListTopicsResponse,
  Theme,
  Topic,
} from '@grpc/models';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {API_ORIGIN} from '@services/api-origin';

@Service()
export class ForumsApi {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/forums';

  summary() {
    return this.#http.get<ForumsUserSummary>(this.#base + '/me/summary', {transferCache: false});
  }
  theme(id: string) {
    return this.#http.get<Theme>(this.#base + '/sections/' + encodeURIComponent(id), {
      transferCache: false,
    });
  }
  topic(id: string) {
    return this.#http.get<Topic>(this.#base + '/topics/' + encodeURIComponent(id), {
      transferCache: false,
    });
  }
  themes(params: Partial<ListThemesRequest>) {
    return this.#http.get<ListThemesResponse>(this.#base + '/sections', {params, transferCache: false});
  }
  topics(params: Partial<ListTopicsRequest>) {
    return this.#http.get<ListTopicsResponse>(this.#base + '/topics', {params, transferCache: false});
  }
  createTopic(body: {
    message: string;
    moderatorAttention: boolean;
    requestId: string;
    topic: Pick<Topic, 'name' | 'subscription' | 'themeId'>;
  }) {
    return this.#http.post<CreateTopicResponse>(this.#base + '/topics', body);
  }
  updateTopic(topic: Topic, change: {status: string} | {themeId: string}) {
    return this.#http.patch(this.#base + '/topics/' + encodeURIComponent(topic.id), change, {
      params: {expectedThemeId: topic.themeId, expectedStatus: topic.status},
    });
  }
}
