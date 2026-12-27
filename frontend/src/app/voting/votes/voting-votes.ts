import type {VotingVariantVotes} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {NgbActiveModal} from '@ng-bootstrap/ng-bootstrap';
import {publicApiResource} from '@services/public-api-resource';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {UserLink} from '../../user/user/user-link';

@Component({
  selector: 'app-voting-votes',
  imports: [ResourceStatus, UserLink],
  templateUrl: './voting-votes.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class VotingVotes {
  protected readonly activeModal = inject(NgbActiveModal);

  readonly #userService = inject(UserService);

  protected readonly cursors = signal(['0']);
  readonly variantID = input<number>();

  protected readonly votesResource = publicApiResource<VotingVariantVotes.AsProtobufJSON>(() => {
    const id = this.variantID();
    return id
      ? {url: 'voting-variants/' + id + '/voters', params: {afterUserId: this.cursors().at(-1) ?? '0'}}
      : undefined;
  });
  protected readonly profilesResource = rxResource({
    params: () => {
      const ids = this.votesResource.hasValue() ? this.votesResource.value().userIds : undefined;
      return ids?.length ? ids : undefined;
    },
    stream: ({params}) => this.#userService.getUserMap$(params),
  });
  protected next(cursor: string) {
    this.cursors.update((history) => [...history, cursor]);
  }
  protected previous() {
    this.cursors.update((history) => history.slice(0, -1));
  }
}
