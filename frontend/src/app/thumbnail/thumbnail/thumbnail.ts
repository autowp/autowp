import type {OnInit, ResourceRef} from '@angular/core';
import type {Picture, User} from '@grpc/spec.pb';

import {DecimalPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject, Injector, input, output} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {PictureItemType, PictureStatus} from '@grpc/spec.pb';
import {AuthService, Role} from '@services/auth-service';
import {UserService} from '@services/user';
import {ModerPicturesPerspectivePicker} from 'app/moder/pictures/perspective-picker/moder-pictures-perspective-picker';
import {UserLink} from 'app/user/user/user-link';

interface ThumbnailAPIPicture extends Picture {
  selected?: boolean;
}

@Component({
  selector: 'app-thumbnail',
  imports: [RouterLink, UserLink, ModerPicturesPerspectivePicker, DecimalPipe],
  templateUrl: './thumbnail.html',
  styleUrl: './thumbnail.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Thumbnail implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #userService = inject(UserService);
  readonly #injector = inject(Injector);

  readonly picture = input.required<ThumbnailAPIPicture>();

  readonly route = input.required<string[]>();

  readonly owner = input<null | User.AsProtobufJSON>();
  readonly selectionDisabled = input(false);
  readonly selectable = input(false);
  readonly selected = output<boolean>();

  readonly showSimilar = input(true);

  protected readonly isModer = this.#auth.hasRole(Role.MODER);
  protected readonly isAuthenticated = this.#auth.authenticated;

  // Perspective is a property of what the picture *depicts*, so only CONTENT picture-items get a
  // picker - offering one for an author (or any other non-content link) makes no sense.
  protected readonly contentPictureItems = computed(() =>
    (this.picture().pictureItems?.items ?? []).filter(
      (pictureItem) => pictureItem.type === PictureItemType.PICTURE_ITEM_CONTENT,
    ),
  );

  // Built in ngOnInit() (with an explicit injector) rather than as a field initializer, like
  // Comments's: its TransferState `id` has to be derived from `picture`, a *required*
  // input, which Angular's compiler forbids reading at field-initializer time.
  protected ownerResource?: ResourceRef<null | undefined | User.AsProtobufJSON>;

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

  protected onPictureSelect(picture: ThumbnailAPIPicture) {
    picture.selected = !picture.selected;
    this.selected.emit(picture.selected);
  }
}
