import type {OnInit, ResourceRef} from '@angular/core';
import type {Picture, User} from '@grpc/spec.pb';

import {AsyncPipe, DecimalPipe} from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  Injector,
  input,
  linkedSignal,
  output,
} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {applyEach, disabled, form, FormField, submit} from '@angular/forms/signals';
import {RouterLink} from '@angular/router';
import {PictureItem, PictureItemType, PictureStatus, UpdatePictureItemRequest} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {AuthService, Role} from '@services/auth-service';
import {UserService} from '@services/user';
import {APIPerspectiveService} from 'app/api/perspective/perspective.service';
import {ToastsService} from 'app/toasts/toasts.service';
import {UserLink} from 'app/user/user/user-link';
import {firstValueFrom} from 'rxjs';
interface ThumbnailAPIPicture extends Picture {
  selected?: boolean;
}

@Component({
  selector: 'app-thumbnail',
  imports: [RouterLink, UserLink, FormField, AsyncPipe, DecimalPipe],
  templateUrl: './thumbnail.html',
  styleUrl: './thumbnail.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Thumbnail implements OnInit {
  readonly #perspectiveService = inject(APIPerspectiveService);
  readonly #auth = inject(AuthService);
  readonly #userService = inject(UserService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #toastService = inject(ToastsService);
  readonly #injector = inject(Injector);

  readonly picture = input.required<ThumbnailAPIPicture>();

  readonly route = input.required<string[]>();

  readonly owner = input<null | User>();
  readonly selectionDisabled = input(false);
  readonly selectable = input(false);
  readonly selected = output<boolean>();

  readonly showSimilar = input(true);

  protected readonly perspectiveOptions$ = this.#perspectiveService.options$;
  protected readonly isModer = this.#auth.hasRole(Role.MODER);
  protected readonly isAuthenticated = this.#auth.authenticated;

  // Perspective is a property of what the picture *depicts*, so only CONTENT picture-items get a
  // picker - offering one for an author (or any other non-content link) makes no sense.
  protected readonly contentPictureItems = computed(() =>
    (this.picture().pictureItems?.items ?? []).filter(
      (pictureItem) => pictureItem.type === PictureItemType.PICTURE_ITEM_CONTENT,
    ),
  );

  readonly #perspectiveModel = linkedSignal(() =>
    this.contentPictureItems().map((item) => ({perspective: String(item.perspectiveId)})),
  );
  protected readonly perspectiveForm = form(this.#perspectiveModel, (path) => {
    applyEach(path, (row) => {
      disabled(row, {when: ({state}) => state.submitting()});
    });
  });

  // Built in ngOnInit() (with an explicit injector) rather than as a field initializer, like
  // Comments's: its TransferState `id` has to be derived from `picture`, a *required*
  // input, which Angular's compiler forbids reading at field-initializer time.
  protected ownerResource?: ResourceRef<null | undefined | User>;

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so a transient error here (this card has no inline slot for an error
  // message, and this component renders once per picture on list pages) just leaves the owner
  // line off the card instead of taking the whole list down.
  protected readonly ownerData = computed(() => {
    if (this.owner() !== undefined) return this.owner();
    return this.ownerResource?.hasValue() ? this.ownerResource.value() : undefined;
  });

  protected readonly PictureStatus = PictureStatus;

  ngOnInit(): void {
    if (this.owner() !== undefined) return;
    // `id` (keyed by the owner) makes this resource seed itself from TransferState on hydration.
    // Without it the owner line in the template - rendered inside an `@if (ownerData(); as owner)`
    // and present in the SSR output, since the server waits for this resource - would be missing
    // from the client's very first (hydrating) render, because the resource restarts at `loading`
    // there: a DOM shape mismatch against the server-rendered markup, on every card of every
    // picture list. Two cards sharing an owner share the id, which is fine: same key, same value.
    this.ownerResource = rxResource({
      id: `thumbnail-owner-${this.picture().ownerId}`,
      injector: this.#injector,
      params: () => this.picture().ownerId,
      stream: ({params: ownerId}) => this.#userService.getUser$(ownerId),
    });
  }

  protected savePerspective(pictureItem: PictureItem, index: number): void {
    const field = this.perspectiveForm[index];
    if (!field) return;
    void submit(field, async () => {
      const perspectiveId = Number(field.perspective().value());
      try {
        await firstValueFrom(
          this.#picturesClient.updatePictureItem(
            new UpdatePictureItemRequest({
              pictureItem: new PictureItem({
                itemId: pictureItem.itemId,
                perspectiveId,
                pictureId: pictureItem.pictureId,
                type: pictureItem.type,
              }),
              updateMask: new FieldMask({paths: ['perspective_id']}),
            }),
          ),
        );
        pictureItem.perspectiveId = perspectiveId;
      } catch (error: unknown) {
        field.perspective().value.set(String(pictureItem.perspectiveId));
        this.#toastService.handleError(error);
      }
    });
  }

  protected onPictureSelect(picture: ThumbnailAPIPicture) {
    picture.selected = !picture.selected;
    this.selected.emit(picture.selected);
  }
}
