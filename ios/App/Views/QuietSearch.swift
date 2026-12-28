import SwiftUI

extension View {
    /// Search that stays out of the way: a magnifying glass in the
    /// navigation bar opens the search field, which closes again when it is
    /// cancelled and empty. Searching is rare, so it takes no row of its own.
    func quietSearch(text: Binding<String>, prompt: String) -> some View {
        modifier(QuietSearch(text: text, prompt: prompt))
    }
}

private struct QuietSearch: ViewModifier {
    @Binding var text: String
    let prompt: String
    @State private var open = false

    func body(content: Content) -> some View {
        Group {
            if open || !text.isEmpty {
                content.searchable(text: $text, isPresented: $open, placement: .navigationBarDrawer(displayMode: .always), prompt: prompt)
            } else {
                content
            }
        }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    open = true
                } label: {
                    Label(prompt, systemImage: "magnifyingglass")
                }
                .accessibilityLabel(Text(Words.ui("phone.search")))
            }
        }
    }
}
