import type {UpdateModerVoteResponse} from '@grpc/spec.pb';
import type {Empty} from '@ngx-grpc/well-known-types';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {DeleteModerVoteRequest, UpdateModerVoteRequest} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {tap} from 'rxjs';

import {APIPictureModerVoteTemplateService} from '../api/picture-moder-vote-template/picture-moder-vote-template.service';

export function validateVoteReason(reason: string) {
  const length = Array.from(reason.trim()).length;
  if (!length) return {kind: 'required'};
  return length > 80 ? {kind: 'tooLong'} : undefined;
}

@Service()
export class PictureModerVoteService {
  readonly #picturesClient = inject(PicturesClient);

  readonly #auth = inject(AuthService);
  readonly #templates = inject(APIPictureModerVoteTemplateService);

  public vote$(pictureId: string, vote: number, reason: string, save = false): Observable<UpdateModerVoteResponse> {
    const subject = this.#auth.subject();
    return this.#picturesClient
      .updateModerVote(new UpdateModerVoteRequest({pictureId, reason: reason.trim(), vote, save}))
      .pipe(
        tap(({template}) => {
          if (template) this.#templates.remember(subject, template);
        }),
      );
  }

  public cancel$(pictureId: string): Observable<Empty> {
    return this.#picturesClient.deleteModerVote(new DeleteModerVoteRequest({pictureId}));
  }
}
