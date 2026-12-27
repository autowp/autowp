import type {UpdateModerVoteResponse} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {AuthService} from '@services/auth-service';
import {PictureActionsApi} from '@services/picture-actions-api';
import {tap} from 'rxjs';

import {APIPictureModerVoteTemplateService} from '../api/picture-moder-vote-template/picture-moder-vote-template.service';

export function validateVoteReason(reason: string) {
  const length = Array.from(reason.trim()).length;
  if (!length) return {kind: 'required'};
  return length > 80 ? {kind: 'tooLong'} : undefined;
}

@Service()
export class PictureModerVoteService {
  readonly #pictureActions = inject(PictureActionsApi);

  readonly #auth = inject(AuthService);
  readonly #templates = inject(APIPictureModerVoteTemplateService);

  public vote$(
    pictureId: string,
    vote: number,
    reason: string,
    save = false,
  ): Observable<UpdateModerVoteResponse.AsProtobufJSON> {
    const subject = this.#auth.subject();
    return this.#pictureActions.moderate(pictureId, reason.trim(), vote, save).pipe(
      tap(({template}) => {
        if (template) this.#templates.remember(subject, template);
      }),
    );
  }

  public cancel$(pictureId: string): Observable<object> {
    return this.#pictureActions.cancelVote(pictureId);
  }
}
