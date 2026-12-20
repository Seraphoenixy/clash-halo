import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:halo/src/state/app_controller.dart';
import 'package:halo/src/theme.dart';
import 'package:halo/src/ui/app.dart';
import 'package:halo/src/ui/pages/connections_page.dart';
import 'package:halo/src/ui/pages/nodes_page.dart';
import 'package:halo/src/ui/pages/subscriptions_page.dart';
import 'package:halo/src/ui/pages/settings_page.dart';
import 'package:halo/src/ui/widgets/sparkline.dart';
import 'package:halo_contracts/halo_contracts.dart';
import 'package:halo_domain/halo_domain.dart';

class _PhoneController extends AppController {
  _PhoneController(String path) : super(dataDir: path);
  @override
  bool get isAndroid => true;
  @override
  NextStep? get nextStep => null;
}

void main() {
  Future<void> show(
    WidgetTester tester,
    Widget child, {
    double width = 360,
  }) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = Size(width, 800);
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        theme: buildHaloTheme(Brightness.dark),
        home: Scaffold(body: child),
      ),
    );
    await tester.pump(const Duration(milliseconds: 100));
  }

  Future<AppController> catalog() async {
    final dir = Directory.systemTemp.createTempSync('halo-layout');
    final c = AppController(dataDir: dir.path);
    addTearDown(() => dir.deleteSync(recursive: true));
    await c.start(connectHost: false);
    c.applySnapshotForTest(
      const RuntimeSnapshot(stateVersion: 2, coreState: CoreState.stopped),
      connected: true,
    );
    c.saveImport(
      importNodes(
        'trojan://pw@a.example.com:443#Alpha\ntrojan://pw@b.example.com:443#Beta',
      ),
    );
    return c;
  }

  testWidgets('桌面操作区与正文右边缘对齐', (tester) async {
    await show(
      tester,
      HaloPageScaffold(
        title: '总览',
        actions: [OutlinedButton(onPressed: () {}, child: const Text('刷新'))],
        child: const SizedBox.expand(),
      ),
      width: 1180,
    );
    expect(
      tester.getRect(find.byType(OutlinedButton)).right,
      1180 - HaloMetrics.contentPadding,
    );
  });

  testWidgets('窄屏无操作时页头只占一行', (tester) async {
    await show(tester, const HaloPageScaffold(title: '设置', child: Text('正文')));
    expect(tester.getTopLeft(find.text('正文')).dy, lessThan(80));
  });

  testWidgets('流量图在左对齐的卡片内使用全部可用宽度', (tester) async {
    await show(
      tester,
      const Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Sparkline(
            samples: [(1, 2), (2, 3)],
            up: Colors.blue,
            down: Colors.green,
            grid: Colors.grey,
          ),
        ],
      ),
    );
    expect(tester.getSize(find.byType(Sparkline)).width, 360);
  });

  testWidgets('手机底栏切换常用页面并通过更多打开导航', (tester) async {
    final c = _PhoneController('unused');
    addTearDown(c.dispose);
    await show(tester, HaloApp(controller: c));
    expect(find.text('VPN'), findsWidgets);
    await tester.tap(find.byKey(const ValueKey('tab-nodes')));
    await tester.pumpAndSettle();
    expect(find.byType(NodesPage), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('open-drawer')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('nav-settings')));
    await tester.pumpAndSettle();
    expect(find.byType(SettingsPage), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('窄屏节点列表可排序和选择，三项测量各自显示', (tester) async {
    final c = await catalog();
    try {
      await show(tester, NodesPage(controller: c), width: 320);
      expect(find.text('Alpha'), findsOneWidget);
      for (final label in ['端口连通', '延迟', '速度']) {
        expect(
          tester.getRect(find.text(label).first).right,
          lessThanOrEqualTo(320),
        );
      }
      await tester.tap(find.byTooltip('切换排序方向'));
      await tester.pump();
      expect(
        tester.getTopLeft(find.text('Beta')).dy,
        lessThan(tester.getTopLeft(find.text('Alpha')).dy),
      );
      await tester.tap(find.text('Alpha'));
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.textContaining('已选 1'), findsOneWidget);
      await tester.pumpWidget(const SizedBox());
    } finally {
      await c.dispose();
    }
  });

  testWidgets('手机连接列表的主机和关闭操作在同一屏内', (tester) async {
    final c = AppController(dataDir: 'unused');
    addTearDown(c.dispose);
    await show(
      tester,
      ConnectionsPage(
        controller: c,
        load: () async => const ConnectionsSnapshot(
          connections: [
            LiveConnection(id: 'a', host: 'example.net', process: 'app'),
          ],
        ),
      ),
    );
    expect(find.text('example.net'), findsOneWidget);
    expect(
      tester.getRect(find.byTooltip('关闭该连接')).right,
      lessThanOrEqualTo(360),
    );
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('横屏和输入法压缩可用高度时仍可浏览节点', (tester) async {
    final c = await catalog();
    try {
      await show(tester, HaloApp(controller: c));
      await tester.tap(find.byKey(const ValueKey('open-drawer')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('nav-nodes')));
      await tester.pumpAndSettle();
      tester.view.viewInsets = const FakeViewPadding(bottom: 460);
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(find.text('Alpha').hitTestable(), findsOneWidget);
      tester.view.resetViewInsets();
      tester.view.physicalSize = const Size(720, 320);
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(find.text('Alpha').hitTestable(), findsOneWidget);
    } finally {
      await tester.pumpWidget(const SizedBox());
      await c.dispose();
    }
  });

  testWidgets('长节点名不挤出窄屏状态栏', (tester) async {
    final c = AppController(dataDir: 'unused');
    addTearDown(c.dispose);
    c.applySnapshotForTest(
      RuntimeSnapshot(
        stateVersion: 1,
        coreState: CoreState.stopped,
        activeNodeId: 'n',
        activeNodeName: '长节点名' * 25,
      ),
      connected: true,
    );
    await show(tester, HaloApp(controller: c), width: 320);
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('窄屏导入表单将解析操作放在名称下方', (tester) async {
    final c = await catalog();
    try {
      await show(
        tester,
        SubscriptionsPage(controller: c, onOpenNodes: () {}),
        width: 320,
      );
      await tester.tap(find.byKey(const ValueKey('sub-import-expand')));
      await tester.pump();
      expect(tester.takeException(), isNull);
      expect(
        tester.getTopLeft(find.text('解析并预览')).dy,
        greaterThan(tester.getBottomLeft(find.byType(TextField).last).dy),
      );
      await tester.pumpWidget(const SizedBox());
    } finally {
      await c.dispose();
    }
  });
}
