import type {ComponentRef, OnDestroy, OnInit} from '@angular/core';
import type {
  MapPictureCluster,
  MapPicturePoint,
  MapPicturePoints,
  MapPoint,
  MapPoints,
  MapSinglePicture,
} from '@grpc/spec.pb';
import type {LatLng, LatLngBounds, Map, MapOptions, Marker} from 'leaflet';
import type {Observable, Subscription} from 'rxjs';

import {DOCUMENT} from '@angular/common';
import {HttpClient} from '@angular/common/http';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  DestroyRef,
  inject,
  signal,
  ViewContainerRef,
} from '@angular/core';
import {takeUntilDestroyed, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {LeafletModule} from '@bluehalo/ngx-leaflet';
import {MapGetPicturePointsRequest} from '@grpc/spec.pb';
import {MapClient} from '@grpc/spec.pbsc';
import {API_ORIGIN} from '@services/api-origin';
import {SKIP_AUTH_HEADER} from '@services/api.service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {divIcon, icon, latLng, marker, Popup, tileLayer} from 'leaflet';
import {BehaviorSubject, catchError, debounceTime, distinctUntilChanged, EMPTY, map, switchMap, tap} from 'rxjs';

import {ToastsService} from '../toasts/toasts.service';
import {MapPopup} from './popup/map-popup';

type MapMode = 'objects' | 'pictures';

// A marker icon built from a picture's own thumbnail is never larger than this on its longer
// side - the backend's picture-thumb-medium format is 350x270, so this is always a downscale.
const MAX_PICTURE_MARKER_SIZE = 100;

// How many zoom levels a cluster click steps in, when zooming into that cluster's area.
const CLUSTER_ZOOM_STEP = 2;

// Half-width, in degrees, of the bounding box used to re-resolve a cluster that was clicked at
// max zoom (see resolveStuckCluster). Small enough that even the finest achievable grid cell
// (this span / pictureGridSize on the backend) separates most nearby-but-distinct pictures,
// without being so small that a normal, deliberately grouped set of nearby photos (e.g. a small
// venue) gets needlessly split apart.
const CLUSTER_RESOLVE_DELTA = 0.0005;

const DEFAULT_CENTER_LAT = 50;
const DEFAULT_CENTER_LNG = 20;
const DEFAULT_ZOOM = 4;

// ~1m of precision at the equator - plenty for restoring a view on refresh, short enough to keep
// the URL readable.
const CENTER_QUERY_PARAM_PRECISION = 5;

function parseQueryParamNumber(value: null | string, fallback: number, min = -Infinity, max = Infinity): number {
  if (!value) {
    return fallback;
  }

  const parsed = Number(value);

  return Number.isFinite(parsed) ? Math.min(max, Math.max(min, parsed)) : fallback;
}

// Leaflet repeats tiles horizontally, but positions markers at their literal longitude.
function visiblePositions(bounds: LatLngBounds, location: {latitude: number; longitude: number}): LatLng[] {
  const first = Math.ceil((bounds.getWest() - location.longitude) / 360);
  const last = Math.floor((bounds.getEast() - location.longitude) / 360);
  const positions: LatLng[] = [];
  for (let copy = first; copy <= last; copy++) {
    positions.push(latLng(location.latitude, location.longitude + copy * 360));
  }
  return positions;
}

function createMarker(position: LatLng): Marker {
  return marker(position, {
    icon: icon({
      iconAnchor: [13, 41],
      iconSize: [25, 41],
      iconUrl: 'assets/marker-icon.png',
      shadowUrl: 'assets/marker-shadow.png',
    }),
  });
}

function clusterSize(count: number): number {
  if (count >= 100) {
    return 50;
  }

  if (count >= 10) {
    return 40;
  }

  return 30;
}

function createClusterMarker(cluster: MapPictureCluster, position: LatLng, onClick: () => void): Marker {
  const size = clusterSize(cluster.count);

  const m = marker(position, {
    icon: divIcon({
      className: 'map-cluster',
      html: `<span>${cluster.count}</span>`,
      iconAnchor: [size / 2, size / 2],
      iconSize: [size, size],
    }),
  });

  m.on('click', onClick);

  return m;
}

@Component({
  selector: 'app-map',
  imports: [RouterLink, LeafletModule],
  templateUrl: './map-page.html',
  styleUrl: './map-page.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MapPage implements OnDestroy, OnInit {
  readonly #destroyRef = inject(DestroyRef);
  readonly #route = inject(ActivatedRoute);
  readonly #router = inject(Router);
  readonly #pageEnv = inject(PageEnvService);
  readonly #viewContainerRef = inject(ViewContainerRef);
  readonly #toastService = inject(ToastsService);
  readonly #languageService = inject(LanguageService);
  readonly #http = inject(HttpClient);
  readonly #apiOrigin = inject(API_ORIGIN);
  readonly #mapClient = inject(MapClient);
  readonly #cdr = inject(ChangeDetectorRef);
  readonly #document = inject(DOCUMENT);

  #clusterRequest?: Subscription;
  #compRef?: ComponentRef<MapPopup>;
  #map?: Map;
  readonly #onFullscreenChange = () => {
    // eslint-disable-next-line sonarjs/different-types-comparison -- both sides are DOM Elements
    this.isFullscreen.set(this.#document.fullscreenElement === this.#map?.getContainer());
    // The map container's size changes with the fullscreen transition, but Leaflet has no way
    // to know that on its own - without this, tiles stay laid out for the old (small) size
    // until the next pan/zoom.
    this.#map?.invalidateSize();
  };

  protected readonly loadFailed = signal(false);
  protected markers: Marker[] = [];
  protected readonly isFullscreen = signal(false);

  readonly #mode$ = this.#route.queryParamMap.pipe(
    map((params): MapMode => (params.get('mode') === 'pictures' ? 'pictures' : 'objects')),
    distinctUntilChanged(),
  );
  protected readonly mode = toSignal(this.#mode$, {requireSync: true});

  readonly #bounds$ = new BehaviorSubject<LatLngBounds | null>(null);

  protected readonly options: MapOptions = {
    center: this.initialCenter(),
    doubleClickZoom: true,
    dragging: true,
    layers: [
      tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
        maxZoom: 18,
      }),
    ],
    zoom: this.initialZoom(),
    zoomAnimation: true,
    zoomControl: true,
  };

  // Read once at construction time (via the route snapshot, not the reactive queryParamMap) so
  // the map is centered correctly on first render - by the time ngOnInit/onMapReady run, Leaflet
  // needs its initial options already in hand.
  private initialCenter(): LatLng {
    const params = this.#route.snapshot.queryParamMap;

    return latLng(
      parseQueryParamNumber(params.get('lat'), DEFAULT_CENTER_LAT, -90, 90),
      parseQueryParamNumber(params.get('lng'), DEFAULT_CENTER_LNG),
    ).wrap();
  }

  private initialZoom(): number {
    return parseQueryParamNumber(this.#route.snapshot.queryParamMap.get('zoom'), DEFAULT_ZOOM, 0, 18);
  }

  // Mirrors the map's current view into the URL (merged with the existing mode param) so a
  // refresh or a switch between objects/pictures mode restores the same view instead of resetting
  // to the default center/zoom. replaceUrl: true replaces the current history entry instead of
  // pushing a new one, so a pan/zoom never adds a browser-history entry - the back button always
  // lands on whatever page was open before this one, never on an earlier map position. Because
  // this still goes through the Router (unlike a raw Location.replaceState call), the Router's own
  // query-param state stays current too, so the Objects/Pictures links' queryParamsHandling="merge"
  // below keeps picking up the latest lat/lng/zoom automatically.
  private updateUrlFromMap(lmap: Map): void {
    const center = lmap.getCenter().wrap();

    void this.#router.navigate([], {
      queryParams: {
        lat: center.lat.toFixed(CENTER_QUERY_PARAM_PRECISION),
        lng: center.lng.toFixed(CENTER_QUERY_PARAM_PRECISION),
        zoom: lmap.getZoom(),
      },
      queryParamsHandling: 'merge',
      replaceUrl: true,
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.MAP});

    this.#mode$
      .pipe(
        switchMap((mode) => {
          this.loadFailed.set(false);
          this.#map?.closePopup();
          this.clearMarkers();
          this.#cdr.markForCheck();

          return this.#bounds$.pipe(
            debounceTime(100),
            switchMap((bounds) => {
              if (!bounds) {
                return EMPTY;
              }

              this.loadFailed.set(false);
              return this.loadMarkers(mode, bounds).pipe(
                catchError((error: unknown) => {
                  this.loadFailed.set(true);
                  this.#toastService.handleError(error);
                  return EMPTY;
                }),
              );
            }),
          );
        }),
        takeUntilDestroyed(this.#destroyRef),
      )
      .subscribe();
  }

  private loadMarkers(mode: MapMode, viewport: LatLngBounds): Observable<MapPicturePoints | MapPoints.AsProtobufJSON> {
    const bounds = viewport.toBBoxString();
    if (mode === 'pictures') {
      return this.#mapClient.getPicturePoints(new MapGetPicturePointsRequest({bounds})).pipe(
        tap((response) => {
          this.renderPictureData(response.points ?? [], viewport);
        }),
      );
    }

    return this.#http
      .get<MapPoints.AsProtobufJSON>(this.#apiOrigin + '/api/v3/map/objects', {
        headers: {[SKIP_AUTH_HEADER]: '1'},
        params: {bounds, language: this.#languageService.language},
      })
      .pipe(
        tap((response) => {
          this.renderData(response.points ?? [], viewport);
        }),
      );
  }

  protected retryMarkers(): void {
    this.#bounds$.next(this.#bounds$.value);
  }

  protected onMapReady(lmap: Map) {
    this.#map = lmap;

    lmap.on('click movestart', () => this.#clusterRequest?.unsubscribe());

    lmap.on('moveend', () => {
      this.#bounds$.next(lmap.getBounds());
      this.updateUrlFromMap(lmap);
    });

    this.#document.addEventListener('fullscreenchange', this.#onFullscreenChange);

    this.#bounds$.next(lmap.getBounds());
  }

  ngOnDestroy(): void {
    this.#clusterRequest?.unsubscribe();
    this.#document.removeEventListener('fullscreenchange', this.#onFullscreenChange);
  }

  protected toggleFullscreen(): void {
    const container = this.#map?.getContainer();

    if (!container) {
      return;
    }

    if (this.#document.fullscreenElement) {
      void this.#document.exitFullscreen();
    } else {
      void container.requestFullscreen();
    }
  }

  private clearMarkers(): void {
    this.#clusterRequest?.unsubscribe();
    for (const m of this.markers) {
      m.remove();
    }
    this.markers = [];
  }

  private renderData(data: MapPoint.AsProtobufJSON[], bounds: LatLngBounds) {
    this.clearMarkers();

    for (const item of data) {
      if (!item.location) continue;
      for (const position of visiblePositions(bounds, item.location)) {
        const m = createMarker(position);

        const popup = new Popup();
        m.on('click', () => {
          if (this.#compRef) {
            this.#compRef.destroy();
          }

          this.#compRef = this.#viewContainerRef.createComponent(MapPopup);
          this.#compRef.setInput('item', item);
          // Render it now, synchronously: its markup is about to be moved into a detached Leaflet
          // popup container, so waiting for a scheduled change-detection pass would set empty
          // content.
          this.#compRef.changeDetectorRef.detectChanges();

          const div = this.#document.createElement('div');
          div.appendChild(this.#compRef.location.nativeElement);

          popup.setContent(div);
        });

        m.bindPopup(popup);

        this.markers.push(m);
      }
    }

    this.#cdr.markForCheck();
  }

  private renderPictureData(points: MapPicturePoint[], bounds: LatLngBounds) {
    this.clearMarkers();

    for (const {picture, cluster} of points) {
      const location = picture?.location ?? cluster?.location;
      if (!location) continue;

      for (const position of visiblePositions(bounds, location)) {
        if (picture) {
          this.markers.push(this.createPictureMarker(picture, position));
        } else if (cluster) {
          this.markers.push(
            createClusterMarker(cluster, position, () => {
              this.openCluster(position);
            }),
          );
        }
      }
    }

    this.#cdr.markForCheck();
  }

  private openCluster(position: LatLng): void {
    if (!this.#map) return;

    const zoom = this.#map.getZoom();
    const maxZoom = this.#map.getMaxZoom();
    if (zoom >= maxZoom) {
      this.resolveStuckCluster(position);
      return;
    }

    this.#map.setView(position, Math.min(zoom + CLUSTER_ZOOM_STEP, maxZoom));
  }

  // Re-queries a small, fixed-size box around a cluster that can no longer be split apart by
  // zooming (see the maxZoom check above), and shows the result in a popup so its pictures are
  // still reachable. Passes individual: true so the backend skips grid clustering for this
  // request entirely - re-clustering that same tiny box with the usual grid could still fragment
  // it into several small sub-clusters instead of a flat, browsable list.
  private resolveStuckCluster(position: LatLng): void {
    const center = position.wrap();
    const bounds = [
      center.lng - CLUSTER_RESOLVE_DELTA,
      center.lat - CLUSTER_RESOLVE_DELTA,
      center.lng + CLUSTER_RESOLVE_DELTA,
      center.lat + CLUSTER_RESOLVE_DELTA,
    ].join(',');

    this.#clusterRequest?.unsubscribe();
    this.#map?.closePopup();
    this.#clusterRequest = this.#mapClient
      .getPicturePoints(new MapGetPicturePointsRequest({bounds, individual: true}))
      .subscribe({
        error: (response: unknown) => {
          this.#toastService.handleError(response);
        },
        next: (response) => {
          this.showClusterResolutionPopup(position, response.points ?? []);
        },
      });
  }

  private showClusterResolutionPopup(position: LatLng, points: MapPicturePoint[]): void {
    if (!this.#map) {
      return;
    }

    const container = this.#document.createElement('div');
    container.className = 'map-cluster-popup';

    for (const point of points) {
      if (point.picture) {
        const picture = point.picture;

        const link = this.#document.createElement('a');
        link.className = 'map-cluster-popup-item';
        this.bindPictureLink(link, picture.identity);

        if (picture.thumb?.src) {
          const img = this.#document.createElement('img');
          img.src = picture.thumb.src;
          img.alt = '';
          link.appendChild(img);
        }

        container.appendChild(link);
      }
    }

    new Popup().setLatLng(position).setContent(container).openOn(this.#map);
  }

  // Real <a href> elements (built via the DOM API, not string interpolation, to avoid any HTML-
  // escaping concerns) rather than a synthetic click target, so picture markers/popup links work
  // natively with keyboard focus + Enter, right-click "open in new tab", and middle-click - none
  // of which a click-only handler on a plain non-anchor element would support. A plain (no
  // modifier keys) left-click is still intercepted to route through Angular's Router instead of a
  // full page navigation; anything else (ctrl/cmd/shift-click, middle-click) is left to the
  // browser's native handling of the href.
  private bindPictureLink(anchor: HTMLAnchorElement, identity: string): void {
    const commands = ['/picture', identity];
    anchor.setAttribute('aria-label', $localize`Picture №${identity}`);
    anchor.href = this.#router.createUrlTree(commands).toString();
    anchor.addEventListener('click', (event: MouseEvent) => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) {
        return;
      }

      this.#clusterRequest?.unsubscribe();
      event.preventDefault();
      void this.#router.navigate(commands);
    });
  }

  private createPictureMarker(picture: MapSinglePicture, position: LatLng): Marker {
    const thumb = picture.thumb;

    const link = this.#document.createElement('a');
    link.className = 'map-picture-marker';
    this.bindPictureLink(link, picture.identity);

    const img = this.#document.createElement('img');
    img.alt = '';
    link.appendChild(img);

    let iconSize: [number, number] = [25, 41];
    let iconAnchor: [number, number] = [13, 41];

    if (thumb?.src && thumb.width > 0 && thumb.height > 0) {
      const scale = MAX_PICTURE_MARKER_SIZE / Math.max(thumb.width, thumb.height);

      iconSize = [thumb.width * scale, thumb.height * scale];
      iconAnchor = [iconSize[0] / 2, iconSize[1] / 2];
      img.src = thumb.src;
    } else {
      img.src = 'assets/marker-icon.png';
    }

    return marker(position, {
      icon: divIcon({className: 'map-picture-marker-icon', html: link, iconAnchor, iconSize}),
    });
  }
}
