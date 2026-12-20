import type {AfterViewInit} from '@angular/core';
import type {PictureItem} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, input, signal} from '@angular/core';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {browserWindow} from '@utils/browser-window';

@Component({
  selector: 'app-gallery-carousel-item-area',
  imports: [NgbTooltip],
  templateUrl: './gallery-area.html',
  styleUrl: './gallery-area.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    '(window:resize)': 'onResize()',
  },
})
export class GalleryArea implements AfterViewInit {
  readonly #window = browserWindow();

  readonly styles = input.required<Record<string, string> | undefined>({});
  readonly area = input.required<PictureItem>();

  readonly #windowHeight = signal<number>(0);

  protected readonly placement = computed<'bottom' | 'top'>(() => {
    const winHeight = this.#windowHeight();
    const styles = this.styles();
    const nodeOffset = Number.parseFloat(styles?.['top'] ?? '0');
    const nodeHeight = Number.parseFloat(styles?.['height'] ?? '0');
    const winCenter = winHeight / 2;
    const nodeCenter = nodeOffset + nodeHeight / 2;

    return winCenter > nodeCenter ? 'bottom' : 'top';
  });

  ngAfterViewInit(): void {
    this.onResize();
  }

  protected onResize() {
    this.#windowHeight.set(this.#window?.innerHeight ?? 0);
  }
}
