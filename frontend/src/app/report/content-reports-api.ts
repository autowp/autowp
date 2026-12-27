import type {ContentReportsResponse, CreateContentReportRequest, ResolveContentReportRequest} from '@grpc/spec.pb';

import {HttpClient, httpResource} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {API_ORIGIN} from '@services/api-origin';

type Submission = CreateContentReportRequest.AsProtobufJSON;

@Service()
export class ContentReportsApi {
  readonly #http = inject(HttpClient);
  readonly #url = inject(API_ORIGIN) + '/api/v3/content-reports';

  public create(body: Partial<Omit<Submission, 'entityType'>> & Pick<Submission, 'entityType'>) {
    return this.#http.post(this.#url, body);
  }

  public list(params: () => undefined | {entityType: string; page: number; status: string}) {
    return httpResource<ContentReportsResponse.AsProtobufJSON>(() => {
      const query = params();
      return query && {url: this.#url, params: query, transferCache: false};
    });
  }

  public resolve({id, ...body}: ResolveContentReportRequest.AsProtobufJSON) {
    return this.#http.put(this.#url + '/' + encodeURIComponent(id) + '/resolution', body);
  }
}
