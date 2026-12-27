import type {Article, ArticlesResponse} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {API_ORIGIN} from '@services/api-origin';
import {SKIP_AUTH_HEADER} from '@services/api.service';

@Service()
export class ArticlesApi {
  readonly #http = inject(HttpClient);
  readonly #url = inject(API_ORIGIN) + '/api/v3/articles';
  readonly #headers = {[SKIP_AUTH_HEADER]: '1'};

  getList(page: number, limit: number) {
    return this.#http.get<ArticlesResponse.AsProtobufJSON>(this.#url, {headers: this.#headers, params: {page, limit}});
  }

  getItemByCatname(catname: string) {
    return this.#http.get<Article.AsProtobufJSON>(this.#url + '/' + encodeURIComponent(catname), {
      headers: this.#headers,
    });
  }
}
