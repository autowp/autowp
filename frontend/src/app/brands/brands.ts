import type {OnInit} from '@angular/core';
import type {BrandsListCharacter} from '@grpc/spec.pb';

import {DOCUMENT} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {GetBrandsRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {errorMessage} from 'app/grpc';

import {brandIcons} from './brand-icons';
import {BrandsItem} from './item/brands-item';

@Component({
  selector: 'app-brands',
  imports: [RouterLink, BrandsItem],
  templateUrl: './brands.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Brands implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #document = inject(DOCUMENT);

  protected readonly itemsResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: 'brands-page',
    stream: () =>
      this.#itemsClient.getBrands(
        new GetBrandsRequest({
          language: this.#languageService.language,
        }),
      ),
  });

  protected readonly iconsData = brandIcons();

  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.BRANDS});
  }

  // A button rather than a link to the fragment, which is what this used to be: index.html carries
  // a <base href>, and a bare `#char42` href resolves against *that*, not against the current URL -
  // so opening one in a new tab landed on the index page with a fragment nothing on it matches.
  // Scrolling the current page is all these do, and a button is what that is.
  protected scrollTo(info: BrandsListCharacter): void {
    const element = this.#document.getElementById('char' + info.id);
    if (element) {
      element.scrollIntoView({behavior: 'smooth'});
    }
  }
}
