import SwiftUI

/// Icon-over-title tabs, like a macOS toolbar. The system segmented control drops icons.
struct PanelTabBar: View {
    @Binding var tab: PanelTab
    let invites: Int
    let active: Int

    var body: some View {
        HStack(spacing: 4) {
            item(.devices, "Devices", "laptopcomputer.and.iphone", badge: 0)
            item(.folders, "Folders", "folder", badge: invites)
            item(.history, "History", "clock.arrow.circlepath", badge: active)
        }
    }

    private func item(_ t: PanelTab, _ title: String, _ symbol: String, badge: Int) -> some View {
        TabButton(title: title, symbol: symbol, badge: badge, selected: tab == t) { tab = t }
    }
}

private struct TabButton: View {
    let title: String
    let symbol: String
    let badge: Int
    let selected: Bool
    let action: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: action) {
            VStack(spacing: 3) {
                Image(systemName: symbol)
                    .font(.system(size: 15))
                    .frame(height: 18)
                    .overlay(alignment: .topTrailing) { badgeView }
                Text(title).font(.caption)
            }
            .foregroundStyle(selected ? Color.accentColor : .secondary)
            .frame(maxWidth: .infinity)
            .padding(.vertical, 5)
            .background(RoundedRectangle(cornerRadius: 6).fill(background))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .accessibilityLabel(badge > 0 ? "\(title), \(badge)" : title)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private var background: Color {
        selected ? Color.primary.opacity(0.09) : hover ? Color.primary.opacity(0.05) : .clear
    }

    @ViewBuilder private var badgeView: some View {
        if badge > 0 {
            Text("\(badge)")
                .font(.system(size: 9, weight: .bold))
                .foregroundStyle(.white)
                .padding(.horizontal, 4)
                .frame(minWidth: 14, minHeight: 14)
                .background(Capsule().fill(Color.red))
                .offset(x: 10, y: -5)
        }
    }
}
