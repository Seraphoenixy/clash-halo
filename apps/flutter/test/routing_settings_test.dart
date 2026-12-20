import 'dart:io';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:halo/src/state/routing_settings.dart';
import 'package:halo_config/halo_config.dart';
import 'package:halo_domain/halo_domain.dart';
import 'package:halo_storage/halo_storage.dart';

/// The Android config is the Windows document plus a forced
/// `route.auto_detect_interface`. Removing that assignment makes the first
/// expectation fail, which is the point: the field is what makes the core
/// protect its own sockets instead of routing them back into tun0.
void main() {
  ProxyNode node() => ProxyNode(
    id: 'n1',
    fingerprint: 'fp',
    name: 'n1',
    protocol: ProxyProtocol.trojan,
    server: 'a.example.com',
    port: 443,
    secrets: const NodeSecrets(password: 'p'),
    tls: const TlsConfig(kind: TlsKind.tls, serverName: 'a.example.com'),
    source: NodeSourceKind.manual,
  );

  test('withTun forces route.auto_detect_interface to true', () {
    final tuned = const RoutingSettings().build(node(), withTun: true);
    expect(
      tuned.ok,
      isTrue,
      reason: tuned.issues.map((issue) => issue.message).join('；'),
    );
    final route = tuned.config!.document['route'] as Map;
    expect(route['auto_detect_interface'], isTrue);
  });

  test('Android 全局 VPN 在 Naive H2 和 H3 下均转发应用 UDP', () {
    for (final quic in [false, true]) {
      final naive = node().copyWith(
        protocol: ProxyProtocol.naive,
        extras: {'naiveQuic': quic},
      );
      final result = const RoutingSettings(
        mode: RouteMode.global,
      ).build(naive, withTun: true);
      expect(result.ok, isTrue);
      // 检查发给 :vpn 的最终文档。quic 选择节点传输，udp_over_tcp 控制应用 UDP。
      final doc = jsonDecode(result.config!.toJsonString()) as Map;
      expect((doc['inbounds'] as List).first['type'], 'tun');
      final target = doc['route']['final'];
      expect(target, 'proxy');
      final outbound = (doc['outbounds'] as List).singleWhere(
        (entry) => entry['tag'] == target,
      );
      expect(outbound['type'], 'naive');
      expect(outbound['quic'] == true, quic);
      expect(outbound['udp_over_tcp'], isTrue);
    }
  });

  test('the generator alone would leave it false when TUN is enabled', () {
    // This is the value RoutingSettings.build has to override. If the
    // generator ever starts emitting true here, the override is no longer the
    // thing keeping protect() working and this test must be revisited.
    final raw = buildConfig(
      ConfigRequest(node: node(), tun: const TunSettings(enabled: true)),
      CoreCapabilities.singbox114,
    );
    expect(raw.ok, isTrue);
    final route = raw.config!.document['route'] as Map;
    expect(route['auto_detect_interface'], isFalse);
  });

  test('IPv6 is off by default and can be enabled', () {
    expect(const RoutingSettings().ipv6, isFalse);
    expect(const RoutingSettings().copyWith(ipv6: true).ipv6, isTrue);
  });

  test('fake-IP is on by default and can be disabled', () {
    expect(const RoutingSettings().fakeIp, isTrue);
    expect(const RoutingSettings().copyWith(fakeIp: false).fakeIp, isFalse);

    final built = RoutingSettings(
      rules: [
        for (final set in builtinRuleSets)
          RoutingRule(
            id: set.tag,
            kind: RuleKind.ruleSet,
            value: set.tag,
            action: set.tag.startsWith('geoip-')
                ? RuleAction.direct
                : RuleAction.proxy,
          ),
      ],
    ).build(node());
    expect(built.ok, isTrue);
    final dns = built.config!.document['dns'] as Map;
    final servers = (dns['servers'] as List).cast<Map<String, Object?>>();
    expect(servers.last, {
      'type': 'fakeip',
      'tag': 'fakeip',
      'inet4_range': kFakeIpv4Range,
    });
    // The direct resolver ships as a bare IPv4 and is upgraded to DoH: the
    // shape matters because under TUN with strict_route the plain-UDP query
    // is the first thing dropped on an interface reconnect.
    expect(servers[1], {
      'type': 'https',
      'tag': 'local',
      'server': '223.5.5.5',
      'path': '/dns-query',
    });
    // Loopback names always resolve locally — the static rule survives
    // edits to the rule list — and the private set keeps router names off
    // Fake-IP while the geosite-private rule is enabled.
    expect(dns['rules'], [
      {
        'domain': ['a.example.com'],
        'server': 'local',
      },
      {'ip_version': 6, 'action': 'predefined', 'rcode': 'NOERROR'},
      {
        'domain_suffix': ['localhost', 'local'],
        'server': 'local',
      },
      {
        'domain_regex': [r'^localhost\.'],
        'server': 'local',
      },
      {
        'rule_set': ['geosite-private'],
        'server': 'local',
      },
      {
        'query_type': ['A'],
        'server': 'fakeip',
      },
    ]);
  });

  test('the unused legacy fake-IP key does not disable the migration', () {
    final dir = Directory.systemTemp.createTempSync('halo-fakeip-migration-');
    final opened = HaloStore.open('${dir.path}/halo.db');
    final repository = SettingsRepository(opened.store!);
    try {
      repository.setRaw('routing.fakeIp', '0');
      expect(RoutingSettings.load(repository).fakeIp, isTrue);

      const RoutingSettings(fakeIp: false).save(repository);
      expect(RoutingSettings.load(repository).fakeIp, isFalse);
      expect(repository.raw('routing.fakeIp.v1'), '0');
    } finally {
      opened.store!.close();
      dir.deleteSync(recursive: true);
    }
  });

  test(
    'LAN CIDRs persist, validate and generate a direct rule in every mode',
    () {
      final dir = Directory.systemTemp.createTempSync('halo-lan-cidrs-');
      final opened = HaloStore.open('${dir.path}/halo.db');
      final repository = SettingsRepository(opened.store!);
      try {
        repository.setRaw(
          'routing.lanCidrs.v1',
          jsonEncode([
            '100.64.0.0/10',
            'FD7A:115C:A1E0::/48',
            '100.64.0.0/10',
            'not-a-cidr',
          ]),
        );
        final settings = RoutingSettings.load(repository);
        expect(settings.lanCidrs, ['100.64.0.0/10', 'fd7a:115c:a1e0::/48']);

        for (final mode in RouteMode.values) {
          final built = settings.copyWith(mode: mode).build(node());
          expect(built.ok, isTrue);
          final rules =
              ((built.config!.document['route'] as Map)['rules'] as List)
                  .cast<Map>();
          final lanAt = rules.indexWhere(
            (rule) => rule['ip_cidr'] == settings.lanCidrs,
          );
          final sniffAt = rules.indexWhere((rule) => rule['action'] == 'sniff');
          expect(lanAt, greaterThanOrEqualTo(0), reason: mode.wire);
          expect(lanAt, lessThan(sniffAt), reason: mode.wire);
          expect(rules[lanAt]['outbound'], 'direct', reason: mode.wire);
        }
      } finally {
        opened.store!.close();
        dir.deleteSync(recursive: true);
      }
    },
  );

  test('IPv6 off suppresses AAAA while leaving A answers resolver-routed', () {
    final off = buildConfig(
      ConfigRequest(node: node(), dns: const DnsSettings(ipv6: false)),
      CoreCapabilities.singbox114,
    );
    expect(off.ok, isTrue);
    final offDns = off.config!.document['dns'] as Map;
    expect(
      (offDns['rules'] as List)
          .cast<Map>()
          .where((rule) => rule['ip_version'] == 6)
          .single,
      {'ip_version': 6, 'action': 'predefined', 'rcode': 'NOERROR'},
    );

    final on = buildConfig(
      ConfigRequest(node: node(), dns: const DnsSettings(ipv6: true)),
      CoreCapabilities.singbox114,
    );
    expect(on.ok, isTrue);
    final onDns = on.config!.document['dns'] as Map;
    expect(
      (onDns['rules'] as List).cast<Map>().where(
        (rule) => rule['ip_version'] == 6,
      ),
      isEmpty,
    );
  });

  test('without TUN the generator already detects the interface', () {
    final desktop = const RoutingSettings().build(node());
    expect(desktop.ok, isTrue);
    final route = desktop.config!.document['route'] as Map;
    expect(route['auto_detect_interface'], isTrue);
  });

  test('the ip rules resolve through the direct resolver, not Fake-IP', () {
    // A domain in no geosite set (trae-api-cn.mchost.guru) is classified by
    // geoip-cn. That only works if `resolve` bypasses the DNS rules; with a
    // bare `resolve` the Fake-IP rule answers and the IP rule sees 198.18.x.x,
    // so the connection fell through to route.final (proxy).
    final built = RoutingSettings(
      rules: [
        for (final set in builtinRuleSets)
          RoutingRule(
            id: set.tag,
            kind: RuleKind.ruleSet,
            value: set.tag,
            action: set.tag.startsWith('geoip-')
                ? RuleAction.direct
                : RuleAction.proxy,
          ),
      ],
    ).build(node());
    expect(built.ok, isTrue);
    final rules = ((built.config!.document['route'] as Map)['rules'] as List)
        .cast<Map>();
    final resolves = rules.where((r) => r['action'] == 'resolve').toList();
    expect(resolves, isNotEmpty);
    for (final resolve in resolves) {
      expect(resolve['server'], 'local');
    }
  });

  group('seeded rule list upgrade', () {
    const legacyDirect = {'geosite-private', 'geoip-private', 'geoip-cn'};

    setUp(() => RoutingSettings.justSeededDefaults = false);
    tearDown(() => RoutingSettings.justSeededDefaults = false);

    List<RoutingRule> legacyDefaults() => [
      for (final set in builtinRuleSets)
        if (set.tag != 'geosite-cn')
          RoutingRule(
            id: set.tag,
            kind: RuleKind.ruleSet,
            value: set.tag,
            action: legacyDirect.contains(set.tag)
                ? RuleAction.direct
                : RuleAction.proxy,
          ),
    ];

    void storeSettings(SettingsRepository repository, List<RoutingRule> rules) {
      repository.setRaw(
        'routing.rules',
        jsonEncode([for (final rule in rules) rule.toJson()]),
      );
    }

    test('an untouched previous default list gains the China-service set', () {
      final dir = Directory.systemTemp.createTempSync('halo-rules-upgrade-');
      final opened = HaloStore.open('${dir.path}/halo.db');
      final repository = SettingsRepository(opened.store!);
      try {
        storeSettings(repository, legacyDefaults());
        expect(RoutingSettings.justSeededDefaults, isFalse);

        final loaded = RoutingSettings.load(repository);
        expect(loaded.rules, hasLength(builtinRuleSets.length));
        expect(loaded.rules.first.value, 'geosite-cn');
        expect(loaded.rules.first.action, RuleAction.direct);
        expect(RoutingSettings.justSeededDefaults, isTrue);

        final stored = jsonDecode(repository.raw('routing.rules')!) as List;
        expect(stored, hasLength(builtinRuleSets.length));
      } finally {
        opened.store!.close();
        dir.deleteSync(recursive: true);
      }
    });

    test('a deleted list stays deleted', () {
      final dir = Directory.systemTemp.createTempSync('halo-rules-deleted-');
      final opened = HaloStore.open('${dir.path}/halo.db');
      final repository = SettingsRepository(opened.store!);
      try {
        repository.setRaw('routing.rules', '[]');
        final loaded = RoutingSettings.load(repository);
        expect(loaded.rules, isEmpty);
        expect(RoutingSettings.justSeededDefaults, isFalse);
      } finally {
        opened.store!.close();
        dir.deleteSync(recursive: true);
      }
    });

    test('an edited list is left alone', () {
      final dir = Directory.systemTemp.createTempSync('halo-rules-edited-');
      final opened = HaloStore.open('${dir.path}/halo.db');
      final repository = SettingsRepository(opened.store!);
      try {
        final edited = legacyDefaults()
          ..removeWhere((rule) => rule.value == 'geosite-geolocation');
        storeSettings(repository, edited);

        final loaded = RoutingSettings.load(repository);
        expect(loaded.rules, hasLength(edited.length));
        expect(
          loaded.rules.map((rule) => rule.value),
          isNot(contains('geosite-cn')),
        );
        expect(RoutingSettings.justSeededDefaults, isFalse);
      } finally {
        opened.store!.close();
        dir.deleteSync(recursive: true);
      }
    });
  });
}
