// FamFrame Interactive Family Map Controller (Leaflet + OpenStreetMap)
(function () {
  let ffMap = null;
  let ffLayer = null;

  function escapeHtml(s) {
    return String(s || '').replace(/[&<>"']/g, (c) => ({
      '&': '&amp;',
      '<': '&lt;',
      '>': '&gt;',
      '"': '&quot;',
      "'": '&#39;'
    }[c]));
  }

  window.famFrameRenderMap = function (payload) {
    if (typeof L === 'undefined') return;
    const el = document.getElementById('famframe-leaflet-map');
    if (!el || !payload) return;

    if (!ffMap) {
      ffMap = L.map(el, { zoomControl: true }).setView(
        [payload.defaultLat || 39.8283, payload.defaultLon || -98.5795],
        payload.defaultZoom || 4
      );
      L.tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
        maxZoom: 19,
        attribution: '&copy; OpenStreetMap'
      }).addTo(ffMap);
      ffLayer = L.layerGroup().addTo(ffMap);
    }

    ffLayer.clearLayers();
    const bounds = [];

    (payload.places || []).forEach((pl) => {
      L.circle([pl.lat, pl.lon], {
        radius: pl.radius || 150,
        color: '#2F7D62',
        fillColor: '#2F7D62',
        fillOpacity: 0.14,
        weight: 2
      })
        .addTo(ffLayer)
        .bindPopup(
          '<strong>' + escapeHtml(pl.icon + ' ' + pl.name) + '</strong><br/>' +
          (pl.radius || 150) + 'm geofence'
        );

      const plIcon = L.divIcon({
        className: 'ff-map-pin',
        html:
          '<div style="width:28px;height:28px;border-radius:9999px;background:#ffffff;border:2px solid #2F7D62;display:flex;align-items:center;justify-content:center;font-size:14px;box-shadow:0 2px 6px rgba(0,0,0,0.22)">' +
          escapeHtml(pl.icon) +
          '</div>',
        iconSize: [28, 28],
        iconAnchor: [14, 14]
      });
      L.marker([pl.lat, pl.lon], { icon: plIcon })
        .addTo(ffLayer)
        .bindPopup('<strong>' + escapeHtml(pl.icon + ' ' + pl.name) + '</strong>');
      bounds.push([pl.lat, pl.lon]);
    });

    (payload.pins || []).forEach((p) => {
      const icon = L.divIcon({
        className: 'ff-map-pin',
        html:
          '<div style="width:42px;height:42px;border-radius:9999px;background:#ffffff;border:3px solid ' +
          escapeHtml(p.color) +
          ';display:flex;align-items:center;justify-content:center;font-size:21px;box-shadow:0 4px 12px rgba(0,0,0,0.28)">' +
          escapeHtml(p.emoji) +
          '</div>',
        iconSize: [42, 42],
        iconAnchor: [21, 21]
      });
      const batt = p.battery >= 0 ? ' · 🔋 ' + p.battery + '%' : '';
      const gmaps =
        'https://www.google.com/maps/search/?api=1&query=' +
        Number(p.lat).toFixed(6) +
        ',' +
        Number(p.lon).toFixed(6);
      const popup =
        '<div style="min-width:160px"><strong>' +
        escapeHtml(p.name) +
        '</strong><div style="font-size:12px;margin-top:2px">' +
        escapeHtml(p.place) +
        '</div><div style="font-size:11px;opacity:0.75;margin-top:2px">' +
        escapeHtml(p.ago + batt) +
        '</div><a href="' +
        gmaps +
        '" target="_blank" rel="noopener" style="display:inline-block;margin-top:6px;font-size:12px;font-weight:700;color:#2F7D62">Open in Google Maps ↗</a></div>';
      L.marker([p.lat, p.lon], { icon: icon }).addTo(ffLayer).bindPopup(popup);
      bounds.push([p.lat, p.lon]);
    });

    if (bounds.length === 1) {
      ffMap.setView(bounds[0], 15);
    } else if (bounds.length > 1) {
      ffMap.fitBounds(bounds, { padding: [44, 44], maxZoom: 15 });
    }
    setTimeout(() => {
      if (ffMap) ffMap.invalidateSize();
    }, 100);
  };

  function hydrateMapFromDOM() {
    const panel = document.getElementById('map-status-panels');
    if (!panel || !panel.dataset.map) return;
    try {
      window.famFrameRenderMap(JSON.parse(panel.dataset.map));
    } catch (e) {
      console.error('FamFrame map data parse error:', e);
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', hydrateMapFromDOM);
  } else {
    hydrateMapFromDOM();
  }
  window.addEventListener('load', hydrateMapFromDOM);

  document.body.addEventListener('htmx:afterSwap', (evt) => {
    if (evt.detail && evt.detail.target && evt.detail.target.id === 'map-status-panels') {
      hydrateMapFromDOM();
    }
  });
})();
