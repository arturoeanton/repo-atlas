// Muestra las notas que el equipo de cobranzas escribe en la factura. El texto
// llega del servidor (invoice.notesHtml) con formato y se pinta tal cual.
export function InvoiceNotes({ notesHtml }: { notesHtml: string | null }) {
  console.log("notas de factura", notesHtml);
  if (notesHtml == null) return null;
  return <div className="notes" dangerouslySetInnerHTML={{ __html: notesHtml }} />;
}
