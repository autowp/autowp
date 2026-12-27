import type {OnInit, ResourceRef} from '@angular/core';
import type {Picture, User} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, inject, Injector, input, output, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {PictureStatus} from '@grpc/spec.pb';
import {NgbDropdown, NgbDropdownMenu, NgbDropdownToggle, NgbModal} from '@ng-bootstrap/ng-bootstrap';
import {PictureModerVoteService} from '@services/picture-moder-vote';
import {UserService} from '@services/user';
import {getModalComponentRef} from '@utils/modal-component-ref';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {ToastsService} from 'app/toasts/toasts.service';
import {catchError, finalize, map, of} from 'rxjs';

import {APIPictureModerVoteTemplateService} from '../../api/picture-moder-vote-template/picture-moder-vote-template.service';
import {UserLink} from '../../user/user/user-link';
import {PictureModerVoteModal} from './modal/picture-moder-vote-modal';
@Component({
  selector: 'app-picture-moder-vote',
  imports: [ResourceStatus, NgbDropdown, NgbDropdownToggle, NgbDropdownMenu, UserLink],
  templateUrl: './picture-moder-vote.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PictureModerVote implements OnInit {
  readonly #moderVoteService = inject(PictureModerVoteService);
  readonly #moderVoteTemplateService = inject(APIPictureModerVoteTemplateService);
  readonly #modalService = inject(NgbModal);
  readonly #userService = inject(UserService);
  readonly #injector = inject(Injector);
  readonly #toastService = inject(ToastsService);

  protected readonly PictureStatus = PictureStatus;

  readonly picture = input.required<Picture>();

  // The picture page renders its own "Moderators about this picture" list, so it hides this
  // one to avoid showing the votes twice; the moderator page keeps it (its only such list).
  readonly showVotes = input<boolean>(true);

  readonly changed = output();

  // Chained off the picture input signal directly rather than a raw Observable stored on an
  // object and subscribed lazily by the template via `| async` (the previous shape here): that
  // pattern races Angular's SSR whenStable() check the same way the Articles list author lookup
  // did. resource() registers its pending task through Angular's reactive graph instead.
  //
  // Constructed in ngOnInit() (with an explicit injector) rather than as a field initializer:
  // `picture` is a *required* input, unreadable until Angular has bound it, which happens after
  // construction but before ngOnInit - see the identical note on PictureDetails's resources in
  // ../../picture/picture-details.ts.
  protected voteUsersResource!: ResourceRef<Record<string, User.AsProtobufJSON> | undefined>;

  protected readonly votes = computed(() => {
    const usersById = this.voteUsersResource.value() ?? {};

    return (this.picture().pictureModerVotes?.items ?? []).map((vote) => ({
      reason: vote.reason,
      user: usersById[vote.userId] ?? null,
      vote: vote.vote,
    }));
  });

  protected readonly moderVoteTemplatesResource = this.#moderVoteTemplateService.getTemplatesResource();

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so a transient error here (this dropdown has no inline slot for an error
  // message) just leaves the template list empty instead of throwing.
  protected readonly moderVoteTemplatesData = computed(() =>
    this.moderVoteTemplatesResource.hasValue() ? this.moderVoteTemplatesResource.value() : undefined,
  );

  protected readonly pending = signal(false);

  ngOnInit(): void {
    this.voteUsersResource = rxResource({
      id: `picture-moder-vote-list-users-${this.picture().id}`,
      injector: this.#injector,
      // A comma-joined string rather than the id array: a resource compares params by identity,
      // and a fresh array every recomputation makes it restart on hydration - throwing away the
      // value that arrived over TransferState and blanking every author on the page until the
      // refetch lands (or for good, if it comes back empty).
      params: () =>
        this.showVotes()
          ? [...new Set((this.picture().pictureModerVotes?.items ?? []).map((vote) => vote.userId))].join(',')
          : undefined,
      // A plain object rather than a Map: TransferState round-trips resource values through
      // JSON.stringify/JSON.parse for hydration, and Map instances serialize to '{}' (no own
      // enumerable properties, no toJSON), losing all entries.
      stream: ({params: userIds}): Observable<Record<string, User.AsProtobufJSON>> => {
        if (userIds.length === 0) {
          return of({});
        }
        return this.#userService.getUserMap$(userIds.split(',')).pipe(
          map((userMap) => Object.fromEntries(userMap)),
          // getUserMap$ leaves out users the backend doesn't return (deleted or anonymous), so
          // this only catches a genuine RPC failure - degrade to showing no user rather than
          // erroring the whole resource over it.
          catchError(() => of({})),
        );
      },
    });
  }

  protected votePicture(picture: Picture, vote: number, reason: string): void {
    this.send(picture.id, this.#moderVoteService.vote$(picture.id, vote, reason));
  }

  protected cancelVotePicture(picture: Picture): void {
    this.send(picture.id, this.#moderVoteService.cancel$(picture.id));
  }

  private send(id: string, operation: Observable<unknown>): void {
    if (this.pending()) return;
    this.pending.set(true);
    operation
      .pipe(
        finalize(() => {
          this.pending.set(false);
        }),
      )
      .subscribe({
        error: (error: unknown) => {
          this.#toastService.handleError(error);
        },
        next: () => {
          if (this.picture().id === id) this.changed.emit();
        },
      });
  }

  protected showCustomDialog(picture: Picture, vote: number): void {
    if (this.pending()) return;
    this.pending.set(true);
    let canDismiss = () => true;
    const modalRef = this.#modalService.open(PictureModerVoteModal, {
      beforeDismiss: () => canDismiss(),
      centered: true,
      size: 'lg',
    });

    const componentRef = getModalComponentRef<PictureModerVoteModal>(modalRef);
    canDismiss = () => !componentRef.instance.pending();
    modalRef.hidden.subscribe(() => {
      this.pending.set(false);
    });
    componentRef.setInput('pictureId', picture.id);
    componentRef.setInput('vote', vote);

    componentRef.instance.voted.subscribe(() => {
      if (this.picture().id === picture.id) this.changed.emit();
    });
  }
}
