import 'dart:async';

import 'package:flutter/material.dart';
import 'package:halo_contracts/halo_contracts.dart';

import '../../ipc/android_vpn.dart';
import '../../state/app_controller.dart';
import '../../theme.dart';
import '../app.dart';
import '../shell.dart';
import '../widgets.dart';

/// Android 的总览页。
///
/// Windows 的总览页以宿主快照为数据源；Android 没有宿主，`snapshot` 恒为
/// null。这里改用 `:vpn` 进程的状态与本地节点表，只展示实际存在的状态：
/// VPN 是否连接、当前节点、分流模式与权限。
class AndroidOverviewPage extends StatefulWidget {
  const AndroidOverviewPage({
    super.key,
    required this.controller,
    this.onOpenPage,
    this.onRunStep,
  });

  final AppController controller;
  final ValueChanged<HaloPage>? onOpenPage;
  final Future<void> Function(NextStep step)? onRunStep;

  @override
  State<AndroidOverviewPage> createState() => _AndroidOverviewPageState();
}

class _AndroidOverviewPageState extends State<AndroidOverviewPage> {
  bool _busy = false;
  bool? _permission;

  AppController get c => widget.controller;

  @override
  void initState() {
    super.initState();
    unawaited(_refreshPermission());
  }

  Future<void> _refreshPermission() async {
    try {
      final granted = await const AndroidVpnClient().permissionGranted();
      if (mounted) setState(() => _permission = granted);
    } on Object {
      if (mounted) setState(() => _permission = null);
    }
  }

  Future<void> _refresh() async {
    await c.refreshAndroidVpnStatus();
    await _refreshPermission();
  }

  Future<void> _start() async {
    if (c.activeNodeId == null) {
      widget.onOpenPage?.call(HaloPage.nodes);
      return;
    }
    setState(() => _busy = true);
    try {
      await c.startCore();
      await _refreshPermission();
      if (mounted) showHaloToast(context, 'VPN 已连接');
    } catch (error) {
      if (mounted) showHaloToast(context, '启动失败：$error');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _stop() async {
    setState(() => _busy = true);
    try {
      await c.stopCore();
      if (mounted) showHaloToast(context, 'VPN 已断开');
    } catch (error) {
      if (mounted) showHaloToast(context, '断开失败：$error');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _setMode(ProxyMode mode) async {
    setState(() => _busy = true);
    try {
      await c.setMode(mode);
    } catch (error) {
      if (mounted) showHaloToast(context, '切换模式失败：$error');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final p = HaloPalette.of(context);
    final text = Theme.of(context).textTheme;
    final status = c.androidVpnStatus;
    final core = c.androidCoreState;
    final hasNode = c.activeNodeId != null;
    final active = c.androidVpnActive;
    final step = c.nextStep;
    final setup = !hasNode && !active;
    final tone = core == CoreState.stopped
        ? p.accent
        : haloAdapt(context, coreStateColor(core));
    final message = setup
        ? step?.detail ?? '选择节点后可启动 VPN。'
        : status?.message.isNotEmpty == true
        ? status!.message
        : '尚未读取到 VPN 服务状态。';

    final statusCard = SectionCard(
      tint: tone,
      padding: const EdgeInsets.all(HaloMetrics.contentPadding),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              CircleAvatar(
                radius: 26,
                backgroundColor: tone.withValues(alpha: 0.13),
                foregroundColor: tone,
                child: Icon(
                  c.androidVpnStarted
                      ? Icons.verified_user_outlined
                      : Icons.shield_outlined,
                  size: 28,
                ),
              ),
              const SizedBox(width: HaloMetrics.cardGap),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text('VPN', style: text.bodySmall),
                    Text(
                      c.androidVpnLabel,
                      style: text.titleLarge?.copyWith(color: tone),
                    ),
                  ],
                ),
              ),
              if (_busy || core == CoreState.starting)
                const SizedBox.square(
                  dimension: 20,
                  child: CircularProgressIndicator(strokeWidth: 2),
                ),
            ],
          ),
          const SizedBox(height: HaloMetrics.cardGap),
          Text(
            message,
            style: text.bodyMedium?.copyWith(
              color: core == CoreState.failed ? tone : p.textSecondary,
            ),
          ),
          const SizedBox(height: HaloMetrics.contentPadding),
          FilledButton.icon(
            onPressed: _busy
                ? null
                : active
                ? _stop
                : setup && step != null && widget.onRunStep != null
                ? () => widget.onRunStep!(step)
                : _start,
            style: FilledButton.styleFrom(
              minimumSize: const Size(0, HaloMetrics.touchTarget),
              backgroundColor: active ? p.card : null,
              foregroundColor: active ? p.textPrimary : null,
            ),
            icon: Icon(
              active
                  ? Icons.power_settings_new
                  : setup
                  ? Icons.arrow_forward
                  : Icons.play_arrow,
              size: 20,
            ),
            label: Text(
              active
                  ? '断开'
                  : setup
                  ? step?.actionLabel ?? '去选择节点'
                  : '启动',
            ),
          ),
        ],
      ),
    );

    final nodeCard = SectionCard(
      title: '当前节点',
      icon: Icons.dns_outlined,
      trailing: TextButton(
        onPressed: () => widget.onOpenPage?.call(HaloPage.nodes),
        child: const Text('更换'),
      ),
      child: SelectableText(c.activeNodeName ?? '未选择', style: text.titleMedium),
    );

    final modeCard = SectionCard(
      title: '分流模式',
      icon: Icons.alt_route,
      child: HaloSelector<ProxyMode>(
        options: const [
          (ProxyMode.rule, '规则'),
          (ProxyMode.global, '全局'),
          (ProxyMode.direct, '直连'),
        ],
        value: ProxyMode.fromWire(c.routing.mode.wire),
        enabled: c.storeReady && !_busy,
        height: HaloMetrics.touchTarget,
        onChanged: c.storeReady && !_busy ? _setMode : null,
      ),
    );

    final infoCard = SectionCard(
      title: '运行信息',
      icon: Icons.info_outline,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          InfoRow(
            label: 'VPN 权限',
            value: switch (_permission) {
              true => '已授权',
              false => '未授权',
              null => '检查中',
            },
          ),
          InfoRow(
            label: '内核进程',
            value: c.androidVpnActive ? ':vpn 运行中' : ':vpn 未运行',
          ),
          InfoRow(label: '数据目录', value: c.dataDir),
        ],
      ),
    );

    return HaloPageScaffold(
      title: '总览',
      maxContentWidth: HaloMetrics.dashboardWidth,
      subtitle: 'VPN 与分流模式',
      actions: [
        OutlinedButton.icon(
          onPressed: _busy ? null : _refresh,
          icon: const Icon(Icons.refresh, size: 15),
          label: const Text('刷新'),
        ),
      ],
      child: LayoutBuilder(
        builder: (context, constraints) {
          final twoColumns = constraints.maxWidth >= HaloMetrics.listBreakpoint;
          return ListView(
            children: [
              statusCard,
              const SizedBox(height: HaloMetrics.cardGap),
              if (twoColumns)
                IntrinsicHeight(
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Expanded(child: nodeCard),
                      const SizedBox(width: HaloMetrics.cardGap),
                      Expanded(child: modeCard),
                    ],
                  ),
                )
              else ...[
                nodeCard,
                const SizedBox(height: HaloMetrics.cardGap),
                modeCard,
              ],
              const SizedBox(height: HaloMetrics.cardGap),
              infoCard,
            ],
          );
        },
      ),
    );
  }
}
