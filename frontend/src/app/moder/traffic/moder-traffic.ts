import type {OnInit} from '@angular/core';
import type {TrafficSourceItem, TrafficTopItem} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {AsyncPipe, DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {IpService} from '@services/ip';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {TrafficApi} from '@services/traffic-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {ToastsService} from 'app/toasts/toasts.service';
import {map} from 'rxjs';

import {UserLink} from '../../user/user/user-link';
import {SourceEditor} from './source-editor';
interface ListItem {
  hostname$: Observable<string>;
  item: TrafficTopItem.AsProtobufJSON;
}

@Component({
  selector: 'app-moder-traffic',
  imports: [ResourceStatus, RouterLink, UserLink, AsyncPipe, DatePipe, SourceEditor],
  templateUrl: './moder-traffic.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerTraffic implements OnInit {
  readonly #trafficApi = inject(TrafficApi);
  readonly #ipService = inject(IpService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);

  readonly #route = inject(ActivatedRoute);
  readonly #queryParams = toSignal(this.#route.queryParamMap, {initialValue: this.#route.snapshot.queryParamMap});

  protected readonly networkView = computed(() => this.#queryParams().get('view') === 'networks');
  protected readonly sourceView = computed(() => this.#queryParams().get('view') === 'sources');
  protected readonly selectedSource = computed(() =>
    this.sourceView() ? (this.#queryParams().get('source') ?? '') : '',
  );
  protected readonly sourcesResource = rxResource({
    params: () => (this.sourceView() ? true : undefined),
    stream: () => this.#trafficApi.sources().pipe(map((response) => response.items ?? [])),
  });
  protected readonly source = computed(() =>
    this.sourcesResource.value()?.find((item) => item.id === this.selectedSource()),
  );
  protected readonly selectedNetwork = computed(() =>
    this.networkView() ? (this.#queryParams().get('network') ?? '') : '',
  );
  protected readonly networksResource = rxResource({
    params: () => (this.networkView() && !this.selectedNetwork() ? true : undefined),
    stream: () => this.#trafficApi.networks().pipe(map((response) => response.items ?? [])),
  });
  protected readonly itemsResource = rxResource({
    params: () =>
      (this.networkView() && !this.selectedNetwork()) || (this.sourceView() && !this.selectedSource())
        ? undefined
        : {network: this.selectedNetwork(), source: this.selectedSource()},
    stream: ({params}) =>
      this.#trafficApi.addresses(params.source, params.network).pipe(map((response) => response.items ?? [])),
  });
  protected readonly items = computed<ListItem[] | undefined>(() =>
    this.itemsResource.hasValue()
      ? this.itemsResource.value().map((item) => ({item, hostname$: this.#ipService.getHostByAddr$(item.ipAddress)}))
      : undefined,
  );

  protected readonly editingSource = signal<TrafficSourceItem.AsProtobufJSON | undefined>(undefined);
  protected readonly creatingSource = signal(false);
  protected readonly deletingSource = signal('');
  protected readonly networkMutation = signal('');

  protected banNetwork(network: string): void {
    this.networkMutation.set(network);
    this.#trafficApi.banNetwork(network).subscribe({
      next: () => {
        this.#reloadBans();
      },
      error: (error: unknown) => {
        this.networkMutation.set('');
        this.#toastService.handleError(error);
      },
    });
  }

  protected unbanRange(network: string): void {
    const [address, bits] = network.split('/');
    if (!address) return;
    const host = !bits || bits === (address.includes(':') ? '128' : '32');
    this.networkMutation.set(network);
    const request = host ? this.#trafficApi.unban(address) : this.#trafficApi.unbanNetwork(network);
    request.subscribe({
      next: () => {
        this.#reloadBans();
      },
      error: (error: unknown) => {
        this.networkMutation.set('');
        this.#toastService.handleError(error);
      },
    });
  }

  protected sourceSaved(): void {
    this.creatingSource.set(false);
    this.editingSource.set(undefined);
    this.sourcesResource.reload();
    this.itemsResource.reload();
  }

  protected deleteSource(id: string): void {
    this.#trafficApi.deleteSource(id).subscribe({
      next: () => {
        this.deletingSource.set('');
        this.sourcesResource.reload();
      },
      error: (error: unknown) => {
        this.#toastService.handleError(error);
      },
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_TRAFFIC,
    });
  }

  protected addToWhitelist(ip: string) {
    this.#trafficApi.whitelist({ipAddress: ip, description: '', sourceId: ''}).subscribe({
      error: (error: unknown) => {
        this.#toastService.handleError(error);
      },
      next: () => {
        this.itemsResource.reload();
      },
    });
  }

  protected addToBlacklist(ip: string) {
    this.#trafficApi
      .ban({
        ipAddress: ip,
        period: 240,
        reason: '',
      })
      .subscribe({
        error: (error: unknown) => {
          this.#toastService.handleError(error);
        },
        next: () => {
          this.itemsResource.reload();
        },
      });
  }

  protected removeFromBlacklist(ip: string) {
    this.#trafficApi.unban(ip).subscribe({
      error: (error: unknown) => {
        this.#toastService.handleError(error);
      },
      next: () => {
        this.itemsResource.reload();
      },
    });
  }
  #reloadBans(): void {
    this.networkMutation.set('');
    this.networksResource.reload();
    this.sourcesResource.reload();
    this.itemsResource.reload();
  }
}
