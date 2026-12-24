import type {OnInit, ResourceRef} from '@angular/core';
import type {FieldTree} from '@angular/forms/signals';
import type {Item} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, Injector, input, linkedSignal, output} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, submit} from '@angular/forms/signals';
import {ItemLink, ItemLinkListOptions, ItemLinks, ItemLinksRequest, SaveItemLinksRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {AuthService, Role} from '@services/auth-service';
import {errorMessage} from 'app/grpc';
import {firstValueFrom} from 'rxjs';

import {ToastsService} from '../../../../toasts/toasts.service';
interface LinksFormValue {
  links: {id: string; name: string; type: string; url: string}[];
  newLink: {name: string; type: string; url: string};
}

@Component({
  selector: 'app-moder-items-item-links',
  imports: [FormField],
  templateUrl: './moder-items-item-links.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemLinks implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #toastService = inject(ToastsService);
  readonly #injector = inject(Injector);

  readonly saved = output<number>();
  readonly item = input.required<Item>();

  protected readonly canEditMeta = this.#auth.hasRole(Role.CARS_MODER);

  protected editForm!: FieldTree<LinksFormValue>;

  // Constructed in ngOnInit() (with an explicit injector) rather than as a field initializer:
  // `item` is a *required* input, unreadable until Angular has bound it, which happens after
  // construction but before ngOnInit.
  protected linksResource!: ResourceRef<ItemLinks | undefined>;

  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.linksResource = rxResource({
      // Seeds status as resolved from TransferState on hydration. Suffixed with item().id read
      // once at construction time - not actually a singleton across different items: a static id
      // would let a second instance of this component, created by navigating away and to a
      // different item's page before Angular's whenStable() ever resolves, match TransferState's
      // still-present entry from the first item and seed itself with the wrong data.
      id: `moder-items-item-links-${this.item().id}`,
      injector: this.#injector,
      params: () => this.item().id,
      stream: ({params: itemId}) =>
        this.#itemsClient.getItemLinks(new ItemLinksRequest({options: new ItemLinkListOptions({itemId})})),
    });
    const model = linkedSignal<LinksFormValue>(() => ({
      links: this.linksResource.hasValue()
        ? (this.linksResource.value().items ?? []).map(({id, name, type, url}) => ({id, name, type, url}))
        : [],
      newLink: {name: '', type: 'default', url: ''},
    }));
    this.editForm = form(
      model,
      (path) => {
        disabled(path, {when: ({state}) => state.submitting()});
      },
      {injector: this.#injector},
    );
  }

  protected saveLinks(itemId: string): void {
    void submit(this.editForm, async () => {
      const value = this.editForm().value();

      if (!this.linksResource.hasValue()) return;
      const before = new Map((this.linksResource.value().items ?? []).map((link) => [link.id, link]));
      const changes: SaveItemLinksRequest.Change[] = [];
      for (const row of value.links) {
        const previous = before.get(row.id);
        if (!previous || (row.url === previous.url && row.name === previous.name && row.type === previous.type))
          continue;
        changes.push(
          new SaveItemLinksRequest.Change({
            previous: new ItemLink(previous),
            value: row.url ? new ItemLink({...row, itemId}) : undefined,
          }),
        );
      }
      if (value.newLink.url)
        changes.push(new SaveItemLinksRequest.Change({value: new ItemLink({...value.newLink, itemId})}));
      if (!changes.length) return;
      try {
        const result = await firstValueFrom(
          this.#itemsClient.saveItemLinks(new SaveItemLinksRequest({itemId, changes})),
        );
        if (this.item().id !== itemId) return;
        this.linksResource.set(new ItemLinks({items: result.items ?? []}));
        this.saved.emit(result.items?.length ?? 0);
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }
}
