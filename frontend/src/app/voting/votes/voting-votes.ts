import {ChangeDetectionStrategy, Component, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {VotingRequest} from '@grpc/spec.pb';
import {VotingsClient} from '@grpc/spec.pbsc';
import {NgbActiveModal} from '@ng-bootstrap/ng-bootstrap';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {map, switchMap} from 'rxjs';

import {UserLink} from '../../user/user/user-link';

@Component({
  selector: 'app-voting-votes',
  imports: [ResourceStatus, UserLink],
  templateUrl: './voting-votes.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class VotingVotes {
  protected readonly activeModal = inject(NgbActiveModal);

  readonly #votingClient = inject(VotingsClient);
  readonly #userService = inject(UserService);

  protected readonly cursors = signal(['0']);
  readonly variantID = input.required<number>();

  protected readonly votesResource = rxResource({
    params: () => ({id: this.variantID(), afterUserId: this.cursors().at(-1) ?? '0'}),
    stream: ({params}) =>
      this.#votingClient.getVotingVariantVotes(new VotingRequest(params)).pipe(
        switchMap((response) =>
          this.#userService.getUserMap$(response.userIds).pipe(
            map((users) => ({
              rows: response.userIds.map((id) => ({id, user: users.get(id)})),
              next: response.nextAfterUserId,
            })),
          ),
        ),
      ),
  });
  protected next(cursor: string) {
    this.cursors.update((history) => [...history, cursor]);
  }
  protected previous() {
    this.cursors.update((history) => history.slice(0, -1));
  }
}
