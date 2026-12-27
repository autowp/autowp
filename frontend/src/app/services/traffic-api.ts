import type {
  TrafficBlacklistItem,
  TrafficNetworksResponse,
  TrafficSourceItem,
  TrafficSourcesResponse,
  TrafficTopResponse,
  TrafficWhitelistItem,
  TrafficWhitelistItems,
} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import {API_ORIGIN} from './api-origin';

type Source = Pick<TrafficSourceItem.AsProtobufJSON, 'dnsSuffixes' | 'id' | 'name' | 'networks' | 'references'>;

@Service()
export class TrafficApi {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3/traffic';

  sources() {
    return this.#http.get<TrafficSourcesResponse.AsProtobufJSON>(this.#base + '/sources', {transferCache: false});
  }
  networks() {
    return this.#http.get<TrafficNetworksResponse.AsProtobufJSON>(this.#base + '/networks', {transferCache: false});
  }
  addresses(source: string, network: string) {
    if (source)
      return this.#http.get<TrafficTopResponse.AsProtobufJSON>(
        this.#base + '/sources/' + encodeURIComponent(source) + '/addresses',
        {transferCache: false},
      );
    if (network)
      return this.#http.get<TrafficTopResponse.AsProtobufJSON>(this.#base + '/network-addresses', {
        params: {network},
        transferCache: false,
      });
    return this.#http.get<TrafficTopResponse.AsProtobufJSON>(this.#base + '/top', {transferCache: false});
  }
  banNetwork(network: string) {
    return this.#http.post(this.#base + '/network-bans', {network, periodHours: 24});
  }
  unbanNetwork(network: string) {
    return this.#http.delete(this.#base + '/network-bans', {params: {network}});
  }
  unban(ip: string) {
    return this.#http.delete(this.#base + '/blacklist/' + encodeURIComponent(ip));
  }
  ban(item: TrafficBlacklistItem.AsProtobufJSON) {
    return this.#http.post(this.#base + '/blacklist', item);
  }
  whitelist(item: TrafficWhitelistItem.AsProtobufJSON) {
    return this.#http.post(this.#base + '/whitelist', item);
  }
  whitelistPage(page: number) {
    return this.#http.get<TrafficWhitelistItems.AsProtobufJSON>(this.#base + '/whitelist', {
      params: {page},
      transferCache: false,
    });
  }
  removeWhitelist(ip: string) {
    return this.#http.delete(this.#base + '/whitelist/' + encodeURIComponent(ip));
  }
  createSource(source: Source) {
    return this.#http.post(this.#base + '/sources', source);
  }
  updateSource({id, ...changes}: Source) {
    return this.#http.patch(this.#base + '/sources/' + encodeURIComponent(id), changes);
  }
  deleteSource(id: string) {
    return this.#http.delete(this.#base + '/sources/' + encodeURIComponent(id));
  }
}
