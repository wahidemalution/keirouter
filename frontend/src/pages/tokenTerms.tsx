import { copy, Copy } from "../lib/portalCopy";
// Paket Token terms: the "Paket Token" part of the terms page at
// /ketentuan#paket-token, which the portal checkout links to. Bump
// TOKEN_TERMS_VERSION together with tokenpkg.TermsVersion in the backend
// whenever this text changes materially.

import { TELEGRAM_URL } from "../components/PublicLayout";
import type { TermsSection } from "./hostingTerms";

export const TOKEN_EFFECTIVE_DATE = "4 Desember 2026";
export const TOKEN_TERMS_VERSION = "2026-12-04";

const LINK = "text-[var(--link)] underline underline-offset-2 hover:opacity-80";

export const TOKEN_SECTIONS: TermsSection[] = [
  {
    id: "paket-token-penerimaan",
    title: "Penerimaan ketentuan",
    body: (
      <>
        <p>
          <Copy id={"Bagian ini berlaku khusus untuk Paket Token dan melengkapi ketentuan umum di atas. Jika ada yang berbeda, bagian ini yang berlaku untuk Paket Token."} en={"This section applies specifically to Token Packages and supplements the general terms above. In the event of a conflict, this section prevails for Token Packages."} /></p>
        <p>
          <Copy id={"Anda menyetujui bagian ini dengan mencentang kotak persetujuan setiap kali membeli paket. Setiap pesanan mencatat versi ketentuan yang Anda setujui beserta waktunya."} en={"You agree to this section by checking the consent box each time you purchase a package. Each order records the version of the terms you accepted and when you accepted them."} /></p>
      </>
    ),
  },
  {
    id: "paket-token-layanan",
    title: "Layanan",
    body: (
      <>
        <p>
          <Copy id={"Paket Token adalah token prabayar yang dijual per family model, misalnya GPT atau Claude. Model setiap family tercantum di halaman "} en={"Token Packages are prepaid tokens sold by model family, such as GPT or Claude. Models in each family are listed on the "} /><a href="/token-pack" className={LINK}><Copy id={"Token AI Frontier"} en={"Frontier AI Tokens"} /></a> <Copy id={"dan di portal. Pembelian pertama yang dibayar membuat satu key token untuk akun Anda, dan key yang sama dipakai untuk semua family yang Anda beli. Key ini terpisah dari API key saldo (pay-as-you-go)."} en={"page and in the portal. Your first paid purchase creates one token API key for your account, which is shared across all purchased families. This key is separate from your pay-as-you-go API key."} /></p>
        <ul className="list-disc space-y-2 pl-5">
          <li>
            <Copy id={"Key token hanya bisa dipakai untuk model dari family yang saldonya masih aktif. Permintaan ke model lain ditolak."} en={"The token key can only be used for models in families with an active balance. Requests to other models are rejected."} /></li>
          <li>
            <Copy id={"Key token hanya bisa dipakai untuk endpoint percakapan (chat). Endpoint gambar, audio, embedding, dan pencarian tidak tersedia untuk key token."} en={"The token key can only be used for chat endpoints. Image, audio, embedding and search endpoints are not available with a token key."} /></li>
          <li>
            <Copy id={"Pemakaian key token tidak memotong saldo, dan pemakaian API key saldo tidak memotong token. Token tidak dapat ditukar menjadi saldo, dan saldo tidak dapat ditukar menjadi token."} en={"Token key usage does not deduct PAYG credit, and PAYG API key usage does not deduct tokens. Tokens cannot be exchanged for credit, nor credit for tokens."} /></li>
        </ul>
      </>
    ),
  },
  {
    id: "paket-token-family",
    title: "Saldo per family",
    body: (
      <>
        <p>
          <Copy id={"Setiap family punya saldo token dan masa aktif sendiri. Pemakaian model sebuah family hanya memotong saldo family itu. Tidak ada saldo gabungan, dan saldo tidak bisa dipindah ke family lain."} en={"Each model family has its own token balance and validity period. Using a model in a family deducts tokens only from that family. Balances are not pooled and cannot be transferred to other families."} /></p>
        <p>
          <Copy id={"Daftar model sebuah family, beserta penyedia yang melayaninya, dapat kami ubah sewaktu-waktu. Perubahan ini juga berlaku untuk saldo yang sudah Anda beli, mulai permintaan berikutnya. Jumlah token dan masa aktif yang sudah Anda beli tidak berubah karenanya."} en={"We may change the models in a family and their providers at any time. Such changes also apply to balances you have already purchased, starting with your next request. They do not change the number of tokens or validity period you purchased."} /></p>
      </>
    ),
  },
  {
    id: "paket-token-sesuai-pembelian",
    title: "Paket sesuai pembelian",
    body: (
      <p>
        <Copy id={"Jumlah token, masa aktif, dan harga yang Anda dapat adalah yang tertera saat checkout. Jika kami mengubah atau menghapus paket setelah Anda checkout, pesanan Anda tetap diproses sesuai isi paket saat checkout."} en={"You receive the token allowance, validity period and price displayed at checkout. If we change or remove a package after checkout, your order will still be processed according to the package terms at checkout."} /></p>
    ),
  },
  {
    id: "paket-token-masa-aktif",
    title: "Masa aktif",
    body: (
      <>
        <p>
          <Copy id={"Masa aktif berlaku per family, sesuai masa aktif yang tertera di paket. Masa aktif sebuah family mulai dihitung saat pembayaran paket pertama family itu dalam satu periode kami terima."} en={"Validity is tracked separately for each family, according to the period shown on the package. A family's validity period begins when we receive payment for its first package in that period."} /></p>
        <p>
          <Copy id={"Saat masa aktif sebuah family berakhir, sisa token family itu hangus dan permintaan ke model family itu ditolak sampai Anda membeli paket token family itu lagi. Family lain yang masih aktif tetap bisa dipakai."} en={"When a family's validity period ends, its remaining tokens expire and requests to that family's models are rejected until you buy another token package for it. Other active families remain available."} /></p>
      </>
    ),
  },
  {
    id: "paket-token-tambah",
    title: "Tambah token dan perpanjangan",
    body: (
      <ul className="list-disc space-y-2 pl-5">
        <li>
          <Copy id={"Membeli paket token sebuah family lagi saat saldo family itu masih aktif hanya menambah token family itu. Tanggal berakhir tidak berubah."} en={"Buying another token package for a family while its balance is active only adds tokens to that family. The expiry date does not change."} /></li>
        <li>
          <Copy id={"Paket masa aktif (misalnya +15 hari) hanya memperpanjang tanggal berakhir family-nya dan tidak menambah token. Paket ini hanya bisa dibeli saat saldo family itu masih aktif."} en={"Validity extensions (e.g. +15 days) only extend the expiry date of the relevant family and do not add tokens. They can only be purchased while that family's balance is active."} /></li>
        <li>
          <Copy id={"Membeli paket token sebuah family setelah masa aktifnya berakhir memulai periode baru family itu dengan masa aktif dari paket tersebut. Sisa token dari periode lama tidak ikut terbawa."} en={"Buying a token package for a family after its validity ends starts a new period using the validity specified in that package. Unused tokens from the previous period do not carry over."} /></li>
      </ul>
    ),
  },
  {
    id: "paket-token-perhitungan",
    title: "Perhitungan token",
    body: (
      <>
        <p>
          <Copy id={"Token yang dihitung adalah token input ditambah token output menurut pencatatan gateway kami, termasuk token reasoning dan token input yang di-cache. Hitungannya 1 token = 1 token untuk semua model dalam satu family, tanpa bobot per model."} en={"We count input plus output tokens as recorded by our gateway, including reasoning tokens and cached input tokens. One token counts as one token for all models within a family, regardless of model."} /></p>
        <p><Copy id={"Sisa token dan tanggal berakhir setiap family dapat Anda lihat di portal."} en={"You can view the remaining tokens and expiry date for each family in the portal."} /></p>
      </>
    ),
  },
  {
    id: "paket-token-permintaan",
    title: "Batas per permintaan",
    body: (
      <ul className="list-disc space-y-2 pl-5">
        <li>
          <Copy id={"Batas output setiap permintaan (misalnya "} en={"We reduce the output limit for each request (e.g. "} /><code className="font-mono text-[13px]">max_tokens</code><Copy id={") kami turunkan bila perlu, sehingga tidak melebihi sisa token di family model tersebut dikurangi perkiraan token input. Jika tidak Anda isi, kami memakai batas output bawaan model, dengan aturan yang sama."} en={") when necessary, so that it does not exceed the remaining tokens in the model family minus the estimated input tokens. If you do not specify it, we use the model's default output limit, subject to the same rule."} /></li>
        <li>
          <Copy id={"Jika sisa token tidak cukup untuk perkiraan input ditambah minimal 1 token output, permintaan ditolak dan tidak ada token yang dipotong."} en={"If the remaining balance cannot cover the estimated input plus at least one output token, the request is rejected without deducting tokens."} /></li>
        <li><Copy id={"Setiap permintaan hanya boleh meminta satu jawaban."} en={"Each request may ask for only one response."} /></li>
        <li>
          <Copy id={"Permintaan yang terputus setelah terkirim ke penyedia, karena Anda menghentikannya, kena timeout, atau koneksi Anda terputus, dihitung sebesar perkiraan token input ditambah seluruh batas output-nya. Jika output yang sudah terkirim lebih besar, yang dihitung adalah output tersebut. Hal yang sama berlaku untuk stream yang selesai tanpa laporan pemakaian dari penyedia."} en={"Requests disconnected after reaching the provider, due to cancellation, timeout or connection loss, are counted as the estimated input tokens plus the full output limit. If more output has already been delivered, that output is counted instead. The same applies to streams that finish without a usage report from the provider."} /></li>
        <li><Copy id={"Permintaan yang gagal di sisi penyedia sebelum ada output sama sekali tidak dihitung."} en={"Requests that fail on the provider's side before any output is produced are not counted."} /></li>
      </ul>
    ),
  },
  {
    id: "paket-token-key",
    title: "Key token",
    body: (
      <>
        <p>
          <Copy id={"Key token tunduk pada batas jumlah permintaan per menit dan jumlah permintaan bersamaan yang kami tetapkan. Batas ini dapat kami ubah sewaktu-waktu."} en={"Token keys are subject to the requests-per-minute and concurrent-request limits we establish. We may change these limits at any time."} /></p>
        <p>
          <Copy id={"Key token bersifat rahasia seperti API key saldo. Semua permintaan dengan key token Anda dianggap berasal dari Anda dan memotong token Anda."} en={"Token keys are confidential, just like PAYG API keys. All requests made with your token key are treated as your requests and deduct your tokens."} /></p>
        <p>
          <Copy id={"Kami dapat menonaktifkan key token yang melanggar ketentuan. Selama nonaktif, permintaan dengan key tersebut ditolak, Anda tidak dapat membeli paket untuknya, dan masa aktif tetap berjalan."} en={"We may disable token keys that violate these terms. While disabled, requests using the key are rejected, you cannot purchase packages for it, and the validity period continues to run."} /></p>
      </>
    ),
  },
  {
    id: "paket-token-pembayaran",
    title: "Pembayaran",
    body: (
      <>
        <p>
          <Copy id={"Paket dibayar di muka melalui gerbang pembayaran di portal. Tautan pembayaran berlaku untuk waktu terbatas. Tautan yang lewat batas waktu batal dengan sendirinya tanpa biaya."} en={"Packages are paid for in advance through the payment gateway in the portal. Payment links are valid for a limited time. Expired links are automatically cancelled without charge."} /></p>
        <p>
          <Copy id={"Pembayaran yang tidak dapat diterapkan tidak menambah token maupun masa aktif. Contohnya pembayaran paket masa aktif yang baru kami terima setelah saldo family-nya berakhir. Pembayaran seperti ini kami tahan untuk ditinjau admin. Hubungi kami melalui"} en={"Payments that cannot be applied do not add tokens or extend validity. One example is payment for a validity extension received after the relevant family's balance has expired. We hold these payments for administrative review. Contact us via"} />{" "}
          <a href={TELEGRAM_URL} target="_blank" rel="noopener noreferrer" className={LINK}>Telegram</a> <Copy id={"dengan bukti pembayaran."} en={"with proof of payment."} /></p>
        <p><Copy id={"Token tidak dapat diuangkan, dipindahkan ke akun lain, atau dipindahkan ke family lain."} en={"Tokens cannot be redeemed for cash, transferred to another account or transferred to a different family."} /></p>
      </>
    ),
  },
  {
    id: "paket-token-harga",
    title: "Perubahan harga dan paket",
    body: (
      <p>
        <Copy id={"Kami dapat mengubah harga, isi, dan daftar paket, serta daftar family dan modelnya. Perubahan harga dan isi paket berlaku untuk checkout berikutnya, tidak untuk pesanan yang sudah Anda checkout. Family yang tidak lagi dijual tetap bisa dipakai pemilik saldonya selama masa aktif family itu belum berakhir."} en={"We may change prices, package contents, package listings, and the list of families and models. Changes to package prices and contents apply to future checkouts, not orders already placed at checkout. Families that are no longer sold remain available to users with an existing balance until that family's validity period ends."} /></p>
    ),
  },
  {
    id: "paket-token-perubahan",
    title: "Perubahan ketentuan",
    body: (
      <p>
        <Copy id={"Kami dapat memperbarui bagian ini. Versi baru berlaku untuk pembelian berikutnya, dan Anda akan diminta menyetujuinya lagi saat itu."} en={"We may update this section. A new version applies to future purchases, and you will be asked to accept it again when purchasing."} /></p>
    ),
  },
];

const moduleTranslations: Record<string, readonly [string, string]> = {
  "4 Desember 2026": [
    "4 Desember 2026",
    "4 December 2026"
  ],
  "Penerimaan ketentuan": [
    "Penerimaan ketentuan",
    "Acceptance of terms"
  ],
  "Layanan": [
    "Layanan",
    "Service"
  ],
  "Saldo per family": [
    "Saldo per family",
    "Balance by model family"
  ],
  "Paket sesuai pembelian": [
    "Paket sesuai pembelian",
    "Package terms at purchase"
  ],
  "Masa aktif": [
    "Masa aktif",
    "Validity period"
  ],
  "Tambah token dan perpanjangan": [
    "Tambah token dan perpanjangan",
    "Adding tokens and extending validity"
  ],
  "Perhitungan token": [
    "Perhitungan token",
    "Token accounting"
  ],
  "Batas per permintaan": [
    "Batas per permintaan",
    "Per-request limits"
  ],
  "Key token": [
    "Key token",
    "Token API key"
  ],
  "Pembayaran": [
    "Pembayaran",
    "Payment"
  ],
  "Perubahan harga dan paket": [
    "Perubahan harga dan paket",
    "Changes to pricing and packages"
  ],
  "Perubahan ketentuan": [
    "Perubahan ketentuan",
    "Changes to these terms"
  ]
};
export const tokenTermLabel = (value: string) => { const pair = moduleTranslations[value]; return pair ? copy(...pair) : value; };
