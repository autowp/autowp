import type {Voting, VotingVariant} from '@grpc/models';

import {DatePipe} from '@angular/common';
import {HttpClient, HttpErrorResponse, httpResource, HttpStatusCode} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, computed, effect, inject, linkedSignal, NgZone} from '@angular/core';
import {toSignal} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, submit} from '@angular/forms/signals';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {CommentsType} from '@grpc/models';
import {NgbModal, NgbProgressbar} from '@ng-bootstrap/ng-bootstrap';
import {API_ORIGIN} from '@services/api-origin';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {browserWindow} from '@utils/browser-window';
import {getModalComponentRef} from '@utils/modal-component-ref';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {firstValueFrom, map} from 'rxjs';

import {Comments} from '../comments/comments/comments';
import {ToastsService} from '../toasts/toasts.service';
import {VotingVotes} from './votes/voting-votes';

const NETWORK_ERROR_STATUS = 0;
const RETRYABLE_VOTE_STATUSES = new Set<number>([
  HttpStatusCode.BadGateway,
  HttpStatusCode.GatewayTimeout,
  HttpStatusCode.InternalServerError,
  HttpStatusCode.RequestTimeout,
  HttpStatusCode.ServiceUnavailable,
  NETWORK_ERROR_STATUS,
]);

@Component({
  selector: 'app-voting',
  imports: [ResourceStatus, RouterLink, FormField, NgbProgressbar, Comments, DatePipe],
  templateUrl: './voting-page.html',
  styleUrl: './voting-page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class VotingPage {
  readonly #zone = inject(NgZone);
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #auth = inject(AuthService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #modalService = inject(NgbModal);
  readonly #toastService = inject(ToastsService);
  readonly #http = inject(HttpClient);
  readonly #api = inject(API_ORIGIN);
  readonly #window = browserWindow();

  readonly #votingID = toSignal(
    this.#route.paramMap.pipe(
      map((params) => {
        const raw = params.get('id') ?? '';
        const id = Number(raw);
        return /^\d+$/.test(raw) && id > 0 && id <= 2_147_483_647 ? id : 0;
      }),
    ),
    {requireSync: true},
  );
  readonly #request = computed(() =>
    authenticatedParams(this.#auth.authenticated(), {id: this.#votingID(), account: this.#auth.account()}),
  );

  protected readonly votingResource = httpResource<Voting>(() => {
    const request = this.#request();
    return request?.id ? {url: this.#api + '/api/v3/votings/' + request.id, transferCache: false} : undefined;
  });

  // Keep the last server snapshot if refreshing the results fails after a confirmed vote.
  protected readonly submitted = linkedSignal({
    source: this.#request,
    computation: (): undefined | Voting => undefined,
  });
  protected readonly poll = computed(() => {
    const poll = this.votingResource.hasValue() ? this.votingResource.value() : this.submitted();
    return (
      poll && {...poll, variants: poll.variants.map((variant) => ({...variant, percent: Number(variant.percent)}))}
    );
  });

  readonly #voteModel = linkedSignal(() => ({
    account: this.#auth.account(),
    id: this.#votingID(),
    selected: '',
    variants: (this.votingResource.hasValue() ? this.votingResource.value().variants : []).map((variant) => ({
      id: variant.id,
      selected: false,
    })),
  }));
  protected readonly voteForm = form(this.#voteModel, (path) => {
    disabled(path, {when: ({state}) => state.submitting()});
  });

  protected readonly CommentsType = CommentsType;

  constructor() {
    effect((onCleanup) => {
      const win = this.#window;
      if (!win || !this.votingResource.hasValue()) return;
      const voting = this.votingResource.value();
      const now = Date.now();
      const begin = this.beginDate(voting)?.getTime();
      const end = this.endDate(voting);
      const boundary = [begin, end && end.getTime() + 1].find((time) => time !== undefined && time > now);
      if (boundary === undefined) return;

      let timeout: number;
      const schedule = () => {
        const remaining = boundary - Date.now();
        if (remaining <= 0) {
          this.#zone.run(() => this.votingResource.reload());
        } else {
          timeout = win.setTimeout(schedule, Math.min(remaining, 2_147_483_647));
        }
      };
      this.#zone.runOutsideAngular(schedule);
      onCleanup(() => {
        win.clearTimeout(timeout);
      });
    });

    effect(() => {
      if (!this.#votingID() || this.votingResource.statusCode() === HttpStatusCode.NotFound) {
        this.#notFound.report();
        return;
      }

      // resource.value() throws while its resource is in an error state - hasValue() is the
      // reactive guard against that, so a non-NOT_FOUND error (surfaced generically by the
      // template instead) doesn't blow up this effect.
      if (!this.votingResource.hasValue()) {
        return;
      }

      const voting = this.votingResource.value();
      this.#pageEnv.set({
        pageId: PageId.VOTING,
        title: voting.name,
      });
    });
  }

  protected vote(voting: Voting): void {
    const request = this.#request();
    if (!request?.authenticated || this.submitted() || !this.isVariantSelected(voting)) return;
    void submit(this.voteForm, async () => {
      const model = this.#voteModel();
      const ids = voting.multivariant
        ? model.variants.filter((variant) => variant.selected).map((variant) => variant.id)
        : [Number(model.selected)];
      try {
        const ballot = this.#http.post(this.#api + '/api/v3/votings/' + voting.id + '/votes', {
          votingVariantVoteIds: ids,
        });
        try {
          await firstValueFrom(ballot);
        } catch (error) {
          // A timeout or disconnect can arrive after the server committed this ballot.
          if (
            request !== this.#request() ||
            !(error instanceof HttpErrorResponse && RETRYABLE_VOTE_STATUSES.has(error.status))
          )
            throw error;
          await firstValueFrom(ballot);
        }
        if (request === this.#request()) {
          this.submitted.set(voting);
          this.votingResource.reload();
        }
      } catch (error: unknown) {
        if (request === this.#request()) {
          this.#toastService.handleError(error);
          this.votingResource.reload();
        }
      }
    });
  }

  protected beginDate(voting: Voting): Date | undefined {
    return voting.beginDate ? new Date(voting.beginDate) : undefined;
  }

  protected endDate(voting: Voting): Date | undefined {
    return voting.endDate ? new Date(voting.endDate) : undefined;
  }

  protected isVariantSelected(voting: Voting): boolean {
    const model = this.#voteModel();
    return voting.multivariant ? model.variants.some((variant) => variant.selected) : Number(model.selected) > 0;
  }

  protected showWhoVoted(variant: VotingVariant): void {
    const modalRef = this.#modalService.open(VotingVotes, {
      centered: true,
      size: 'lg',
    });

    const componentRef = getModalComponentRef<VotingVotes>(modalRef);
    componentRef.setInput('variantID', variant.id);
  }
}
